"use strict";
// hop web UI – plain JS, no build step.

const $ = (id) => document.getElementById(id);
const LS = { key: "wl.key", device: "wl.device", name: "wl.name", platform: "wl.platform" };
const NEVER = -1;

// Same heuristic as the desktop client (internal/client/secret.go).
function looksLikeSecret(s) {
  s = (s || "").trim();
  const n = [...s].length;
  if (n < 8 || n > 128 || /\s/.test(s)) return false;
  if (n >= 16 && /^(ghp_|gho_|github_pat_|glpat-|sk-|sk_live_|pk_live_|xox[abpr]-|AKIA|eyJ)/.test(s)) return true;
  const low = s.toLowerCase();
  if (low.includes("://") || low.startsWith("www.") || /^[^@\s]+@[^@\s]+\.[A-Za-z]{2,}$/.test(s) ||
      s.startsWith("/") || s.startsWith("~/") || s.includes("\\") || /^[0-9 .,:/+\-()]+$/.test(s)) return false;
  let lower = false, upper = false, digit = false, symbol = false;
  for (const c of s) {
    if (/\p{Ll}/u.test(c)) lower = true;
    else if (/\p{Lu}/u.test(c)) upper = true;
    else if (/\p{Nd}/u.test(c)) digit = true;
    else if (!",.;:'\"-()".includes(c)) symbol = true;
  }
  if ([lower, upper, digit, symbol].filter(Boolean).length >= 3) return true;
  return n >= 20 && digit && (lower || upper);
}

const state = {
  key: localStorage.getItem(LS.key) || "",
  deviceId: localStorage.getItem(LS.device) || "",
  deviceName: localStorage.getItem(LS.name) || "",
  platform: localStorage.getItem(LS.platform) || "web",
  me: null,
  items: [],
  devices: [],
  ws: null,
  wsRetry: 0,
  newIds: new Set(),
  revealed: new Set(),
  editing: null, // {id, draft} while a text is being edited
  mask: localStorage.getItem("wl.mask") !== "0",
  // dock = the small desktop window: just the items. Remembered per window.
  dock: sessionStorage.getItem("hop.view") === "dock",
};

if (!state.deviceId) {
  state.deviceId = "web-" + randomHex(12);
  localStorage.setItem(LS.device, state.deviceId);
}

function randomHex(n) {
  const b = new Uint8Array(n);
  crypto.getRandomValues(b);
  return Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
}

function guessDeviceName() {
  const ua = navigator.userAgent;
  const browser = /Edg\//.test(ua) ? "Edge" : /Firefox\//.test(ua) ? "Firefox" : /Chrome\//.test(ua) ? "Chrome" : /Safari\//.test(ua) ? "Safari" : "Browser";
  const os = /Windows/.test(ua) ? "Windows" : /Android/.test(ua) ? "Android" : /iPhone|iPad/.test(ua) ? "iOS" : /Mac OS/.test(ua) ? "macOS" : /Linux/.test(ua) ? "Linux" : "";
  return `${browser}${os ? " auf " + os : ""}`;
}

// ---------- API ----------

async function api(method, path, body, opts = {}) {
  const headers = {
    Authorization: "Bearer " + state.key,
    "X-Device-Id": state.deviceId,
    "X-Device-Name": encodeURIComponent(state.deviceName),
    "X-Device-Platform": state.platform,
  };
  let payload;
  if (body !== undefined && !(body instanceof Blob)) {
    headers["Content-Type"] = "application/json";
    payload = JSON.stringify(body);
  } else {
    payload = body;
  }
  const res = await fetch(path, { method, headers, body: payload, ...opts });
  if (!res.ok) {
    let msg = res.statusText;
    try { msg = (await res.json()).error || msg; } catch (_) {}
    const err = new Error(msg);
    err.status = res.status;
    throw err;
  }
  if (res.status === 204) return null;
  const ct = res.headers.get("Content-Type") || "";
  return ct.includes("application/json") ? res.json() : res.blob();
}

// ---------- helpers ----------

function el(tag, attrs = {}, ...children) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k === "class") e.className = v;
    else if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else if (v !== undefined && v !== null && v !== false) e.setAttribute(k, v === true ? "" : v);
  }
  for (const c of children.flat()) {
    if (c === null || c === undefined || c === false) continue;
    e.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return e;
}

function fmtBytes(n) {
  if (n < 1024) return n + " B";
  const u = ["KB", "MB", "GB"];
  let i = -1;
  do { n /= 1024; i++; } while (n >= 1024 && i < u.length - 1);
  return n.toFixed(n < 10 ? 1 : 0) + " " + u[i];
}

function fmtAgo(d) {
  const s = Math.round((Date.now() - new Date(d).getTime()) / 1000);
  if (s < 45) return "gerade eben";
  if (s < 3600) return `vor ${Math.round(s / 60)} Min.`;
  if (s < 86400) return `vor ${Math.round(s / 3600)} Std.`;
  return `vor ${Math.round(s / 86400)} Tagen`;
}

function isNever(it) { return it.never || new Date(it.expires).getFullYear() >= 9999; }

function fmtLeft(d) {
  if (new Date(d).getFullYear() >= 9999) return "wird nicht gelöscht";
  const s = Math.round((new Date(d).getTime() - Date.now()) / 1000);
  if (s <= 0) return "abgelaufen";
  if (s < 3600) return `noch ${Math.max(1, Math.round(s / 60))} Min.`;
  if (s < 86400 * 2) return `noch ${Math.round(s / 3600)} Std.`;
  return `noch ${Math.round(s / 86400)} Tage`;
}

function fmtDuration(sec) {
  if (sec === NEVER) return "nie";
  if (sec % 86400 === 0) return sec / 86400 === 1 ? "1 Tag" : `${sec / 86400} Tagen`;
  if (sec % 3600 === 0) return sec / 3600 === 1 ? "1 Stunde" : `${sec / 3600} Stunden`;
  return `${Math.round(sec / 60)} Minuten`;
}

let toastTimer;
function toast(msg) {
  const t = $("toast");
  t.textContent = msg;
  t.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => (t.hidden = true), 2600);
}

// ask shows a question in the page and resolves to true/false – or, with an input
// value, to the entered text or null.
function ask({ title, text, ok = "OK", danger = false, value }) {
  return new Promise((resolve) => {
    const input = value !== undefined && el("input", { value, maxlength: 200, "aria-label": title });
    const form = el("form", { method: "dialog" },
      el("div", { class: "ask-body" }, el("h2", {}, title), text && el("p", {}, text), input),
      el("div", { class: "ask-bar" },
        el("button", { class: "primary" + (danger ? " destructive" : ""), value: "ok" }, ok),
        el("button", { value: "", type: "button", autofocus: danger, onclick: () => d.close("") }, "Abbrechen")));
    const d = el("dialog", { class: "ask" }, form);
    d.addEventListener("close", () => { d.remove(); const yes = d.returnValue === "ok"; resolve(input ? (yes ? input.value.trim() : null) : yes); });
    document.body.append(d);
    d.showModal();
    if (input) { input.focus(); input.select(); }
  });
}

async function copyText(text, msg) {
  try {
    await navigator.clipboard.writeText(text);
  } catch (_) {
    const ta = el("textarea", {}, text);
    document.body.append(ta);
    ta.select();
    document.execCommand("copy");
    ta.remove();
  }
  toast(msg || "In die Zwischenablage kopiert");
}

function platformLabel(p) {
  return { windows: "Windows", linux: "Linux", android: "Android", web: "Browser", darwin: "macOS", cli: "Kommandozeile" }[p] || p || "";
}

// ---------- login ----------

function showLogin(err) {
  $("app").hidden = true;
  $("login").hidden = false;
  $("login-key").value = state.key;
  $("login-device").value = state.deviceName || guessDeviceName();
  $("login-error").hidden = !err;
  $("login-error").textContent = err || "";
}

$("login-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  state.key = $("login-key").value.trim().toLowerCase();
  state.deviceName = $("login-device").value.trim();
  try {
    await start();
    localStorage.setItem(LS.key, state.key);
    localStorage.setItem(LS.name, state.deviceName);
  } catch (err) {
    showLogin(err.message);
  }
});

$("logout").addEventListener("click", async () => {
  if (!await ask({ title: "Abmelden?", text: "Dieses Gerät wird aus der Liste entfernt.", ok: "Abmelden" })) return;
  try { await api("DELETE", "/api/v1/devices/" + encodeURIComponent(state.deviceId)); } catch (_) {}
  localStorage.removeItem(LS.key);
  state.key = "";
  if (state.ws) { state.ws.onclose = null; state.ws.close(); }
  showLogin();
});

// ---------- main ----------

async function start() {
  state.me = await api("GET", "/api/v1/me");
  $("login").hidden = true;
  $("app").hidden = false;
  renderWho();
  $("tab-users").hidden = !state.me.user.admin;
  setupTTL();
  setupSettings();
  await Promise.all([loadItems(), loadDevices()]);
  connectWS();
  loadPair();
}

function renderWho() {
  $("whoami").textContent = `${state.me.user.name} · ${state.deviceName}`;
}

// Lifetimes offered in selects (seconds; -1 = never). "never" only if the server allows it.
function ttlChoices(extra = []) {
  const srv = state.me.server;
  const max = srv.max_ttl > 0 ? srv.max_ttl : Infinity;
  const list = [...new Set([600, 3600, 6 * 3600, srv.ttl, 86400, 3 * 86400, 7 * 86400, 30 * 86400, ...extra])]
    .filter((s) => s > 0 && s <= max).sort((a, b) => a - b);
  if (srv.max_ttl > 0 && !list.includes(srv.max_ttl)) list.push(srv.max_ttl);
  if (srv.never) list.push(NEVER);
  return list;
}

function userDefaultTTL() {
  return state.me.settings?.default_ttl || state.me.server.ttl;
}

function setupTTL() {
  const sel = $("ttl");
  sel.textContent = "";
  sel.append(el("option", { value: 0 }, `Standard (${fmtDuration(userDefaultTTL())})`));
  for (const s of ttlChoices()) sel.append(el("option", { value: s }, fmtDuration(s)));
}

// ---------- settings ----------

function setupSettings() {
  $("set-device").textContent = state.deviceName;
  $("set-mask").checked = state.mask;
  $("set-user").textContent = state.me.user.name;
  $("set-server").textContent = location.host;
  const cur = state.me.settings?.default_ttl || 0;
  const preset = $("def-ttl-preset");
  preset.textContent = "";
  preset.append(el("option", { value: 0 }, `Server-Standard (${fmtDuration(state.me.server.ttl)})`));
  const choices = ttlChoices();
  for (const s of choices) preset.append(el("option", { value: s }, s === NEVER ? "Nie löschen" : "nach " + fmtDuration(s)));
  preset.append(el("option", { value: "custom" }, "Eigene Dauer …"));
  if (cur === 0 || choices.includes(cur)) {
    preset.value = String(cur);
  } else {
    preset.value = "custom";
    const unit = cur % 86400 === 0 ? 86400 : cur % 3600 === 0 ? 3600 : 60;
    $("def-ttl-unit").value = String(unit);
    $("def-ttl-num").value = Math.round(cur / unit);
  }
  $("def-ttl-custom").hidden = preset.value !== "custom";
  const max = state.me.server.max_ttl;
  $("def-ttl-hint").textContent = max > 0
    ? `Dieser Server löscht spätestens nach ${fmtDuration(max)}.`
    : "„Nie löschen“: Inhalte bleiben, bis du sie löschst (bzw. bis das Limit an Einträgen erreicht ist).";
}

$("def-ttl-preset").addEventListener("change", () => {
  $("def-ttl-custom").hidden = $("def-ttl-preset").value !== "custom";
});

$("def-ttl-save").addEventListener("click", async () => {
  let v = $("def-ttl-preset").value;
  v = v === "custom" ? Math.max(1, parseInt($("def-ttl-num").value, 10) || 1) * parseInt($("def-ttl-unit").value, 10) : parseInt(v, 10);
  try {
    state.me = await api("PATCH", "/api/v1/me", { default_ttl: v });
    setupTTL();
    setupSettings();
    toast("Gespeichert – neue Inhalte: " + (v === 0 ? "Server-Standard" : v === NEVER ? "nie löschen" : "löschen nach " + fmtDuration(v)));
  } catch (e) { toast(e.message); }
});

$("set-mask").addEventListener("change", () => {
  state.mask = $("set-mask").checked;
  localStorage.setItem("wl.mask", state.mask ? "1" : "0");
  state.revealed.clear();
  renderItems();
});

$("set-rename").addEventListener("click", () => renameSelf());
$("set-app-open").addEventListener("click", () => nativeSend({ cmd: "settings" }));

async function loadItems() {
  const r = await api("GET", "/api/v1/items");
  state.items = r.items;
  renderItems();
}

async function loadDevices() {
  const r = await api("GET", "/api/v1/devices");
  state.devices = r.devices;
  renderDevices();
}

async function loadPair() {
  try {
    const p = await api("GET", "/api/v1/pair");
    $("pair-server").textContent = p.server;
    state.publicBase = p.server;
    $("set-server").textContent = p.server;
    $("pair-key").textContent = p.key;
    $("pair-link").textContent = p.link;
    const qr = await api("GET", "/api/v1/pair/qr.png");
    $("qr").src = URL.createObjectURL(qr);
  } catch (_) {}
}

// ---------- items ----------

// Icons (24×24, stroke = currentColor)
const ICONS = {
  copy: '<rect x="9" y="9" width="12" height="12" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/>',
  download: '<path d="M12 3v12M7 10l5 5 5-5M4 21h16"/>',
  share: '<circle cx="18" cy="5" r="3"/><circle cx="6" cy="12" r="3"/><circle cx="18" cy="19" r="3"/><path d="M8.6 13.5l6.8 4M15.4 6.5l-6.8 4"/>',
  link: '<path d="M10 13a5 5 0 0 0 7.5.5l3-3a5 5 0 0 0-7-7l-1.7 1.7"/><path d="M14 11a5 5 0 0 0-7.5-.5l-3 3a5 5 0 0 0 7 7l1.7-1.7"/>',
  unlink: '<path d="M10 13a5 5 0 0 0 7.5.5l3-3a5 5 0 0 0-7-7l-1.7 1.7"/><path d="M14 11a5 5 0 0 0-7.5-.5l-3 3a5 5 0 0 0 7 7l1.7-1.7"/><path d="M3 3l18 18"/>',
  edit: '<path d="M12 20h9"/><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4z"/>',
  trash: '<path d="M3 6h18M8 6V4h8v2M19 6l-1 14H6L5 6M10 11v6M14 11v6"/>',
  check: '<path d="M20 6L9 17l-5-5"/>',
  x: '<path d="M18 6L6 18M6 6l12 12"/>',
  eye: '<path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12z"/><circle cx="12" cy="12" r="3"/>',
  play: '<path d="M8 5v14l11-7z" fill="currentColor"/>',
  expand: '<path d="M15 3h6v6M9 21H3v-6M21 3l-7 7M3 21l7-7"/>',
  menu: '<path d="M4 6h16M4 12h16M4 18h16"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  dock: '<path d="M4 14h6v6M20 10h-6V4M14 10l7-7M3 21l7-7"/>',
  more: '<circle cx="5" cy="12" r="1.6" fill="currentColor" stroke="none"/><circle cx="12" cy="12" r="1.6" fill="currentColor" stroke="none"/><circle cx="19" cy="12" r="1.6" fill="currentColor" stroke="none"/>',
  search: '<circle cx="11" cy="11" r="7"/><path d="M21 21l-4.3-4.3"/>',
  file: '<path d="M14 3H6a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V9z"/><path d="M14 3v6h6"/>',
  external: '<path d="M14 3h7v7M21 3l-9 9M19 14v5a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2h5"/>',
};

// The same icons in the icon font of Windows, used in the windows of the desktop client.
const win = window.hopWin || null; // {kind: "main" | "flyout"}, set by the client
const GLYPHS = {
  copy: "\uE8C8", download: "\uE896", share: "\uE72D", link: "\uE71B", unlink: "\uE894", edit: "\uE70F", trash: "\uE74D",
  check: "\uE73E", x: "\uE711", eye: "\uE7B3", play: "\uE768", expand: "\uE740", menu: "\uE8A7", plus: "\uE710", dock: "\uE73F",
  more: "\uE712", search: "\uE721", file: "\uE8A5", external: "\uE8A7",
  items: "\uE77F", devices: "\uE772", pair: "\uED14", users: "\uE716", settings: "\uE713",
};

function icon(name) {
  if (win) return el("i", { class: "fi", "aria-hidden": "true" }, GLYPHS[name]);
  const s = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  s.setAttribute("viewBox", "0 0 24 24");
  s.setAttribute("class", "ic");
  s.setAttribute("aria-hidden", "true");
  s.innerHTML = ICONS[name]; // static markup from the table above
  return s;
}

function iconButton(name, title, onclick, cls = "") {
  return el("button", { class: "ib " + cls, title, "aria-label": title, onclick }, icon(name));
}

function mediaKind(it) {
  if (it.kind !== "file") return "";
  const m = it.mime || "";
  if (/^image\/(png|jpeg|gif|webp|bmp|avif)$/.test(m)) return "image";
  if (/^video\//.test(m)) return "video";
  if (/^audio\//.test(m)) return "audio";
  return "";
}

function isImageItem(it) { return mediaKind(it) === "image"; }

function matches(it) {
  const kind = $("kind").value;
  if (kind === "text" && it.kind !== "text") return false;
  if (kind === "file" && it.kind !== "file") return false;
  if (kind === "image" && !isImageItem(it)) return false;
  if (kind === "media" && !["video", "audio"].includes(mediaKind(it))) return false;
  if (kind === "link" && !(it.kind === "text" && findLinks(it.text).length)) return false;
  if (kind === "shared" && !it.share_url) return false;
  const q = $("search").value.trim().toLowerCase();
  if (!q) return true;
  return [it.text, it.file_name, it.device_name].some((v) => v && v.toLowerCase().includes(q));
}

// Item cards are cached by id and only rebuilt when the item or its view state changes,
// so a playing video or an open editor survives live updates.
const nodes = new Map();

function itemSig(it) {
  return JSON.stringify(it) + "|" + state.dock + state.mask + state.revealed.has(it.id) + (state.editing?.id === it.id) + (previews.has(firstLink(it)) ? "p" : "");
}

function renderItems() {
  const ul = $("items");
  $("count-items").textContent = state.items.length;
  $("items-empty").hidden = state.items.length > 0;
  $("clear").hidden = state.items.length === 0;
  const shown = state.items.filter(matches);
  $("items-nomatch").hidden = !(state.items.length > 0 && shown.length === 0);
  const total = state.items.reduce((a, i) => a + i.size, 0);
  const filtered = shown.length !== state.items.length ? `${shown.length} von ` : "";
  $("usage").textContent = state.items.length ? `${filtered}${state.items.length} Inhalte · ${fmtBytes(total)}` : "";

  const want = [];
  const keep = new Set();
  for (const it of shown) {
    const sig = itemSig(it);
    let n = nodes.get(it.id);
    if (!n || n.sig !== sig) {
      const node = state.dock ? renderCard(it) : renderItem(it);
      if (n) n.node.replaceWith(node);
      n = { sig, node };
      nodes.set(it.id, n);
    }
    keep.add(it.id);
    want.push(n.node);
  }
  for (const [id, n] of nodes) if (!keep.has(id)) { n.node.remove(); if (!state.items.some((i) => i.id === id)) nodes.delete(id); }
  // put the nodes in order without detaching ones already in place
  let ref = ul.firstChild;
  for (const node of want) {
    if (node === ref) { ref = ref.nextSibling; continue; }
    ul.insertBefore(node, ref);
  }
  while (ref) { const next = ref.nextSibling; ref.remove(); ref = next; }
  refreshTimes();
}

// relative times are updated in place (see renderItems)
function refreshTimes() {
  for (const e of document.querySelectorAll("#items [data-ago]")) e.textContent = fmtAgo(e.dataset.ago);
  for (const e of document.querySelectorAll("#items [data-left]")) e.textContent = fmtLeft(e.dataset.left);
}

$("search").addEventListener("input", renderItems);
$("kind").addEventListener("change", renderItems);

// ---------- links in texts ----------

const LINK_RE = /\b(?:https?:\/\/|www\.)[^\s<>"'`]+/gi;

function trimLink(u) {
  // drop trailing punctuation that usually belongs to the sentence, keep balanced brackets
  while (/[.,;:!?'"»”)\]}>]$/.test(u)) {
    const last = u.slice(-1);
    const open = { ")": "(", "]": "[", "}": "{" }[last];
    if (open && u.split(open).length - 1 >= u.split(last).length - 1) break;
    u = u.slice(0, -1);
  }
  return u;
}

function findLinks(text) {
  const out = [];
  for (const m of (text || "").matchAll(LINK_RE)) {
    const raw = trimLink(m[0]);
    const href = raw.toLowerCase().startsWith("www.") ? "https://" + raw : raw;
    try { const u = new URL(href); if (u.protocol === "http:" || u.protocol === "https:") out.push({ index: m.index, raw, href: u.href }); } catch (_) {}
  }
  return out;
}

function firstLink(it) {
  if (it.kind !== "text" || (state.mask && !state.revealed.has(it.id) && looksLikeSecret(it.text))) return "";
  const l = findLinks(it.text);
  return l.length ? l[0].href : "";
}

// Text with clickable links (DOM nodes, never innerHTML).
function linkified(text) {
  const frag = document.createDocumentFragment();
  let pos = 0;
  for (const l of findLinks(text)) {
    if (l.index > pos) frag.append(text.slice(pos, l.index));
    frag.append(el("a", { href: l.href, target: "_blank", rel: "noopener noreferrer", class: "tlink", onclick: (e) => e.stopPropagation() }, l.raw));
    pos = l.index + l.raw.length;
  }
  if (pos < text.length) frag.append(text.slice(pos));
  return frag;
}

// ---------- link previews ----------

const previews = new Map(); // url -> preview object | null (none)
const previewLoading = new Set();

function loadPreview(url) {
  if (previews.has(url) || previewLoading.has(url)) return;
  previewLoading.add(url);
  api("GET", "/api/v1/preview?url=" + encodeURIComponent(url))
    .then((p) => previews.set(url, p))
    .catch(() => previews.set(url, null))
    .finally(() => { previewLoading.delete(url); renderItems(); });
}

function previewCard(url) {
  if (!previews.has(url)) { loadPreview(url); return null; }
  const p = previews.get(url);
  if (!p || (!p.title && !p.image)) return null;
  const thumb = p.image && el("div", { class: "lp-thumb" + (p.kind === "video" ? " video" : "") },
    el("img", { src: p.image, alt: "", loading: "lazy", referrerpolicy: "no-referrer", onerror: (e) => e.target.parentNode.remove() }),
    p.kind === "video" && el("span", { class: "lp-play" }, icon("play")));
  return el("a", { class: "lp", href: url, target: "_blank", rel: "noopener noreferrer", title: url },
    thumb,
    el("div", { class: "lp-text" },
      el("div", { class: "lp-title" }, p.title || url),
      el("div", { class: "lp-site" }, p.site || new URL(url).hostname)));
}

// ---------- one item ----------

function renderItem(it) {
  const isText = it.kind === "text";
  const media = mediaKind(it);
  const ext = isText ? "TXT" : (it.file_name.split(".").pop() || "").slice(0, 4).toUpperCase() || "FILE";
  const thumb = el("div", { class: "item-icon" + (media === "image" ? " zoomable" : ""), onclick: media === "image" ? () => openLightbox(it) : null },
    media === "image" ? el("img", { src: it.download_url + "?inline=1", alt: "", loading: "lazy" }) :
    media === "video" || media === "audio" ? icon("play") : ext);

  const secret = isText && state.mask && !state.revealed.has(it.id) && looksLikeSecret(it.text);
  const editing = state.editing?.id === it.id;
  let body;
  if (editing) {
    const ta = el("textarea", { class: "edit-area", rows: Math.min(10, Math.max(3, it.text.split("\n").length + 1)) }, state.editing.draft);
    ta.addEventListener("input", () => (state.editing.draft = ta.value));
    ta.addEventListener("keydown", (e) => {
      if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) { e.preventDefault(); saveEdit(it); }
      if (e.key === "Escape") { e.stopPropagation(); cancelEdit(); }
    });
    setTimeout(() => { ta.focus(); ta.setSelectionRange(ta.value.length, ta.value.length); }, 0);
    body = ta;
  } else if (secret) {
    body = el("div", { class: "item-secret" }, el("span", { class: "dots" }, "••••••••••"),
      el("button", { class: "linkish small", title: "Mögliches Passwort – Klicken zum Anzeigen", onclick: () => { state.revealed.add(it.id); renderItems(); } }, "anzeigen"));
  } else if (isText) {
    const pre = el("pre", { class: "item-text", title: "Klicken zum Auf-/Zuklappen" }, linkified(it.text));
    pre.title = state.dock ? "Klicken zum Kopieren" : "Klicken zum Auf-/Zuklappen";
    pre.addEventListener("click", () => {
      if (getSelection().toString()) return;
      if (state.dock) copyText(it.text); else pre.classList.toggle("open");
    });
    const url = firstLink(it);
    body = el("div", {}, pre, url && previewCard(url));
  } else {
    const src = it.download_url + "?inline=1";
    body = el("div", {}, el("div", { class: "item-file" }, it.file_name),
      media === "image" && el("img", { class: "item-preview", src, alt: it.file_name, loading: "lazy", title: "Klicken zum Vergrößern", onclick: () => openLightbox(it) }),
      media === "video" && el("video", { class: "item-media", src, controls: true, preload: "metadata", playsinline: true }),
      media === "audio" && el("audio", { class: "item-audio", src, controls: true, preload: "none" }));
  }

  const from = it.device_id === state.deviceId ? "von diesem Gerät" : it.device_name ? "von " + it.device_name : "";
  const meta = el("div", { class: "meta" },
    el("span", { "data-ago": it.created }, fmtAgo(it.created)),
    from && el("span", { class: "from" }, from),
    el("span", {}, isText ? `${[...it.text].length} Zeichen` : fmtBytes(it.size)),
    it.edited && el("span", { title: "bearbeitet " + new Date(it.edited).toLocaleString() }, "bearbeitet"),
    expiryControl(it),
    it.share_url && el("span", { class: "tag shared", title: shareURL(it) }, "öffentlich"));

  const actions = el("div", { class: "actions" });
  if (editing) {
    actions.append(
      iconButton("check", "Speichern (Strg+Enter)", () => saveEdit(it), "primary"),
      iconButton("x", "Abbrechen (Esc)", cancelEdit));
  } else {
    if (isText) actions.append(iconButton("copy", "Kopieren", () => copyText(it.text)));
    if (media === "image" && window.ClipboardItem) actions.append(iconButton("copy", "Bild kopieren", () => copyImage(it)));
    if (!isText) {
      const a = el("a", { class: "ib", href: it.download_url, download: it.file_name, title: "Herunterladen", "aria-label": "Herunterladen" }, icon("download"));
      actions.append(a);
    }
    if (it.share_url) {
      actions.append(iconButton("link", "Öffentlichen Link kopieren", () => copyText(shareURL(it), "Öffentlicher Link kopiert"), "on"));
      actions.append(iconButton("unlink", "Öffentlichen Link deaktivieren", () => unshare(it)));
    } else {
      actions.append(iconButton("share", "Teilen – öffentlichen Link für Personen ohne hop erstellen", () => share(it)));
    }
    actions.append(iconButton("edit", isText ? "Bearbeiten" : "Umbenennen", () => startEdit(it)));
    actions.append(iconButton("trash", "Löschen", () => deleteItem(it.id), "danger"));
  }

  const li = el("li", { class: "item" + (state.newIds.has(it.id) ? " new" : "") + (editing ? " editing" : "") },
    thumb, el("div", { class: "item-body" }, body, el("div", { class: "item-foot" }, meta, actions)));
  state.newIds.delete(it.id);
  return li;
}

// ---------- card list (small window / Windows flyout, like the clipboard history Win+V) ----------

// In the Windows flyout and main window the page talks to the hop tray app (WebView2).
const native = window.chrome?.webview && (win || sessionStorage.getItem("hop.flyout") === "1" || /[#&]flyout=1/.test(location.hash)) ? window.chrome.webview : null;
function nativeSend(msg) { native?.postMessage(JSON.stringify(msg)); }

// Choosing an entry: in the flyout it is pasted into the program you came from (like
// Win+V); elsewhere it is copied (text, images) or downloaded.
async function pick(it) {
  const media = mediaKind(it);
  if (it.kind === "text") {
    if (native) return nativeSend({ cmd: "pick", id: it.id });
    return copyText(it.text);
  }
  if (media === "image" && window.ClipboardItem) {
    await copyImage(it);
    if (native) nativeSend({ cmd: "pasted" });
    return;
  }
  if (native) return nativeSend({ cmd: "download", id: it.id });
  const a = el("a", { href: it.download_url, download: it.file_name });
  document.body.append(a); a.click(); a.remove();
}

function renderCard(it) {
  const isText = it.kind === "text";
  const media = mediaKind(it);
  const editing = state.editing?.id === it.id;
  const secret = isText && state.mask && !state.revealed.has(it.id) && looksLikeSecret(it.text);
  let body;
  if (editing) {
    const ta = el("textarea", { class: "edit-area", rows: Math.min(8, Math.max(3, it.text.split("\n").length + 1)) }, state.editing.draft);
    ta.addEventListener("input", () => (state.editing.draft = ta.value));
    ta.addEventListener("keydown", (e) => {
      if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) { e.preventDefault(); saveEdit(it); }
      if (e.key === "Escape") { e.stopPropagation(); cancelEdit(); }
    });
    setTimeout(() => { ta.focus(); ta.setSelectionRange(ta.value.length, ta.value.length); }, 0);
    body = el("div", {}, ta, el("div", { class: "card-edit" },
      el("button", { class: "small", onclick: cancelEdit }, "Abbrechen"),
      el("button", { class: "small primary", onclick: () => saveEdit(it) }, "Speichern")));
  } else if (secret) {
    body = el("div", { class: "item-secret" }, el("span", { class: "dots" }, "••••••••••"),
      el("button", { class: "linkish small", title: "Mögliches Passwort", onclick: (e) => { e.stopPropagation(); state.revealed.add(it.id); renderItems(); } }, "anzeigen"));
  } else if (isText) {
    const url = firstLink(it);
    body = el("div", {}, el("div", { class: "card-text" }, linkified(it.text)), url && previewCard(url));
  } else if (media === "image") {
    body = el("img", { class: "card-img", src: it.download_url + "?inline=1", alt: it.file_name, loading: "lazy" });
  } else if (media === "video") {
    body = el("div", {}, el("video", { class: "card-video", src: it.download_url + "?inline=1", controls: true, preload: "metadata", playsinline: true }), el("div", { class: "card-name" }, it.file_name));
  } else if (media === "audio") {
    body = el("div", {}, el("div", { class: "card-name" }, it.file_name), el("audio", { class: "card-audio", src: it.download_url + "?inline=1", controls: true, preload: "none" }));
  } else {
    const ext = (it.file_name.split(".").pop() || "").slice(0, 4).toUpperCase();
    body = el("div", { class: "card-file" }, el("span", { class: "card-ext" }, ext || icon("file")),
      el("div", { class: "card-file-text" }, el("div", { class: "card-name" }, it.file_name), el("div", { class: "card-meta" }, fmtBytes(it.size))));
  }
  const from = it.device_id === state.deviceId ? "" : it.device_name;
  const meta = el("div", { class: "card-meta" },
    el("span", { "data-ago": it.created }, fmtAgo(it.created)),
    from && el("span", {}, " · " + from),
    it.share_url && el("span", { class: "card-tag", title: "Öffentlich geteilt" }, " · öffentlich"));
  const more = el("button", { class: "ib card-more", title: "Weitere Aktionen", "aria-label": "Weitere Aktionen",
    onclick: (e) => { e.stopPropagation(); openCardMenu(it, more); } }, icon("more"));
  const li = el("li", { class: "card" + (editing ? " editing" : "") + (state.newIds.has(it.id) ? " new" : ""), tabindex: editing ? -1 : 0,
    title: editing ? "" : isText ? "Klicken zum Einfügen" : media === "image" ? "Klicken zum Kopieren" : "Klicken zum Öffnen/Herunterladen" },
    body, meta, !editing && more);
  li.addEventListener("click", (e) => {
    if (editing || e.target.closest("a, button, video, audio, textarea, .item-secret")) return;
    if (getSelection().toString()) return;
    pick(it);
  });
  li.addEventListener("keydown", (e) => {
    if (e.target !== li) return;
    if (e.key === "Enter" || e.key === " ") { e.preventDefault(); pick(it); }
    if (e.key === "Delete") { (li.nextElementSibling || li.previousElementSibling || $("search")).focus(); deleteItem(it.id); }
  });
  state.newIds.delete(it.id);
  return li;
}

function closeCardMenu() { $("card-menu")?.remove(); }

function openCardMenu(it, anchor) {
  const open = $("card-menu")?.dataset.id === it.id;
  closeCardMenu();
  if (open) return;
  const media = mediaKind(it);
  const isText = it.kind === "text";
  const entry = (ic, label, fn, cls = "") => el("button", { class: "menu-entry " + cls, onclick: (e) => { e.stopPropagation(); closeCardMenu(); fn(); } }, icon(ic), label);
  const m = el("div", { id: "card-menu", class: "card-menu", "data-id": it.id, role: "menu" });
  if (isText) m.append(entry("copy", "Nur kopieren", () => native ? (nativeSend({ cmd: "copy", id: it.id }), toast("In die Zwischenablage kopiert")) : copyText(it.text)));
  if (media === "image" && window.ClipboardItem) m.append(entry("copy", "Bild kopieren", () => copyImage(it)));
  if (media === "image") m.append(entry("expand", "Groß anzeigen", () => openLightbox(it)));
  if (!isText) m.append(entry("download", "Herunterladen", () => native ? nativeSend({ cmd: "download", id: it.id }) : pick(it)));
  if (it.share_url) {
    m.append(entry("link", "Öffentlichen Link kopieren", () => copyText(shareURL(it), "Öffentlicher Link kopiert")));
    m.append(entry("unlink", "Link deaktivieren", () => unshare(it)));
  } else {
    m.append(entry("share", "Öffentlich teilen", () => share(it)));
  }
  m.append(entry("edit", isText ? "Bearbeiten" : "Umbenennen", () => startEdit(it)));
  m.append(entry("trash", "Löschen", () => deleteItem(it.id), "danger"));
  document.body.append(m);
  const r = anchor.getBoundingClientRect();
  const h = m.offsetHeight, w = m.offsetWidth;
  m.style.left = Math.max(6, Math.min(r.right - w, innerWidth - w - 6)) + "px";
  m.style.top = (r.bottom + h + 6 > innerHeight ? Math.max(6, r.top - h - 4) : r.bottom + 4) + "px";
}
document.addEventListener("click", (e) => { if (!e.target.closest("#card-menu")) closeCardMenu(); });
window.addEventListener("blur", closeCardMenu);

// Arrow keys move through the cards, from and back to the search field.
document.addEventListener("keydown", (e) => {
  if (!state.dock || state.editing || !["ArrowDown", "ArrowUp"].includes(e.key)) return;
  const cur = document.activeElement, card = cur?.closest?.(".items > li");
  if (!card && cur !== $("search") && cur !== document.body) return;
  const next = e.key === "ArrowDown" ? (card ? card.nextElementSibling : $("items").firstElementChild) : card && (card.previousElementSibling || $("search"));
  if (next) { e.preventDefault(); next.focus(); next.scrollIntoView({ block: "nearest" }); }
});

// The flyout calls these when it opens or closes.
window.hopShown = () => {
  closeCardMenu();
  const s = $("search");
  if (s.value) { s.value = ""; s.dispatchEvent(new Event("input")); }
  document.querySelector("main").scrollTop = 0;
  s.focus();
};
window.hopHidden = () => { closeCardMenu(); closeLightbox(); document.querySelectorAll("video, audio").forEach((m) => m.pause()); };

if (native) {
  // links and downloads open in the normal browser / via hop, not inside the flyout
  document.addEventListener("click", (e) => {
    const a = e.target.closest("a[href]");
    if (!a) return;
    if (a.hasAttribute("download")) {
      const id = a.getAttribute("href").match(/^\/dl\/([^/]+)\//)?.[1];
      if (win && id) { e.preventDefault(); nativeSend({ cmd: "download", id }); toast("Wird heruntergeladen …"); }
      return;
    }
    if (a.target === "_blank" || /^https?:/.test(a.getAttribute("href"))) { e.preventDefault(); nativeSend({ cmd: "open", url: a.href }); }
  }, true);
  document.addEventListener("keydown", (e) => {
    if (e.key !== "Escape" || win?.kind === "main" || document.querySelector("dialog[open]")) return;
    if ($("card-menu")) { closeCardMenu(); return; }
    if (!state.editing && !$("lightbox")) nativeSend({ cmd: "close" });
  }, true);
}

function startEdit(it) {
  if (it.kind !== "text") return renameFile(it);
  if (state.mask && looksLikeSecret(it.text)) state.revealed.add(it.id);
  state.editing = { id: it.id, draft: it.text };
  renderItems();
}

function cancelEdit() {
  state.editing = null;
  renderItems();
}

async function saveEdit(it) {
  const text = state.editing?.draft ?? "";
  if (!text.trim()) return toast("Text ist leer – zum Entfernen bitte löschen");
  if (text === it.text) return cancelEdit();
  try {
    const u = await api("PATCH", "/api/v1/items/" + it.id, { text });
    state.editing = null;
    updateItem(u);
    toast("Gespeichert");
  } catch (e) { toast(e.message); }
}

async function renameFile(it) {
  const name = await ask({ title: "Datei umbenennen", value: it.file_name, ok: "Umbenennen" });
  if (!name || name === it.file_name) return;
  try { updateItem(await api("PATCH", "/api/v1/items/" + it.id, { file_name: name })); toast("Umbenannt"); }
  catch (e) { toast(e.message); }
}

// Clicking the remaining lifetime lets you change it.
function expiryControl(it) {
  const span = el("button", { class: "linkish", "data-left": it.expires, title: isNever(it) ? "Ablauf ändern" : `Wird gelöscht am ${new Date(it.expires).toLocaleString()} – klicken zum Ändern` }, fmtLeft(it.expires));
  span.addEventListener("click", () => {
    const sel = el("select", { class: "inline-select" },
      el("option", { value: "" }, "löschen nach …"),
      ttlChoices().map((s) => el("option", { value: s }, s === NEVER ? "nie löschen" : fmtDuration(s))));
    const done = () => sel.replaceWith(span);
    sel.addEventListener("change", async () => {
      if (!sel.value) return done();
      try { updateItem(await api("PATCH", "/api/v1/items/" + it.id, { ttl: parseInt(sel.value, 10) })); toast("Ablauf geändert"); }
      catch (e) { toast(e.message); done(); }
    });
    sel.addEventListener("blur", done);
    span.replaceWith(sel);
    sel.focus();
  });
  return span;
}

function shareURL(it) {
  const base = state.publicBase || location.origin;
  return new URL(it.share_url, base).href;
}

async function share(it) {
  if (!await ask({ title: "Öffentlichen Link erstellen?", text: `Jeder mit dem Link kann ${it.kind === "text" ? "diesen Text" : `„${it.file_name}“`} sehen, bis der Inhalt gelöscht wird oder abläuft (${fmtLeft(it.expires)}).`, ok: "Link erstellen" })) return;
  try {
    const u = await api("POST", `/api/v1/items/${it.id}/share`);
    updateItem(u);
    copyText(shareURL(u), "Öffentlicher Link kopiert");
  } catch (e) { toast(e.message); }
}

async function unshare(it) {
  try { updateItem(await api("DELETE", `/api/v1/items/${it.id}/share`)); toast("Link deaktiviert"); }
  catch (e) { toast(e.message); }
}

function updateItem(it) {
  const i = state.items.findIndex((x) => x.id === it.id);
  if (i >= 0) {
    // keep a local edit open; the server copy wins once the editor is closed
    state.items[i] = it;
    renderItems();
  }
}

// ---------- image lightbox ----------

function openLightbox(it) {
  closeLightbox();
  const img = el("img", { src: it.download_url + "?inline=1", alt: it.file_name });
  const box = el("div", { id: "lightbox", class: "lightbox", onclick: (e) => { if (e.target === box || e.target === img) closeLightbox(); } },
    el("div", { class: "lb-bar" },
      el("span", { class: "lb-name" }, it.file_name, el("span", { class: "muted" }, " · " + fmtBytes(it.size))),
      el("a", { class: "button small primary", href: it.download_url, download: it.file_name }, "Herunterladen"),
      window.ClipboardItem && el("button", { class: "small", onclick: () => copyImage(it) }, "Kopieren"),
      el("button", { class: "small", title: "Schließen (Esc)", onclick: closeLightbox }, "✕")),
    img);
  document.body.append(box);
}

function closeLightbox() { $("lightbox")?.remove(); }

document.addEventListener("keydown", (e) => { if (e.key === "Escape" && !document.querySelector("dialog[open]")) { closeLightbox(); if (state.editing) cancelEdit(); } });

async function copyImage(it) {
  try {
    const blob = await (await fetch(it.download_url + "?inline=1")).blob();
    const png = blob.type === "image/png" ? blob : await toPng(blob);
    await navigator.clipboard.write([new ClipboardItem({ "image/png": png })]);
    toast("Bild kopiert");
  } catch (e) {
    toast("Bild konnte nicht kopiert werden: " + e.message);
  }
}

async function toPng(blob) {
  const bmp = await createImageBitmap(blob);
  const c = el("canvas", { width: bmp.width, height: bmp.height });
  c.getContext("2d").drawImage(bmp, 0, 0);
  return new Promise((r) => c.toBlob(r, "image/png"));
}

async function deleteItem(id) {
  try {
    await api("DELETE", "/api/v1/items/" + id);
    removeItems([id]);
  } catch (e) { toast(e.message); }
}

function removeItems(ids) {
  const s = new Set(ids);
  state.items = state.items.filter((i) => !s.has(i.id));
  renderItems();
}

function addItem(it) {
  if (state.items.some((i) => i.id === it.id)) return;
  state.newIds.add(it.id);
  state.items.unshift(it);
  renderItems();
}

$("clear").addEventListener("click", async () => {
  if (!await ask({ title: "Alles löschen?", text: "Alle Inhalte werden auf allen deinen Geräten aus hop gelöscht.", ok: "Alles löschen", danger: true })) return;
  try {
    await api("DELETE", "/api/v1/items");
    state.items = [];
    renderItems();
  } catch (e) { toast(e.message); }
});

function renderDevices() {
  const ul = $("devices");
  ul.textContent = "";
  const online = state.devices.filter((d) => d.online).length;
  $("count-devices").textContent = online + "/" + state.devices.length;
  state.online = online;
  renderLive();
  for (const d of state.devices) {
    const self = d.id === state.deviceId;
    const actions = el("div", { class: "actions" });
    if (self) {
      actions.append(el("button", { class: "small ghost", onclick: renameSelf }, "Umbenennen"));
    } else {
      actions.append(el("button", { class: "small ghost danger", onclick: () => removeDevice(d) }, "Entfernen"));
    }
    ul.append(el("li", { class: "device" },
      el("span", { class: "dot" + (d.online ? " on" : ""), title: d.online ? "online" : "offline" }),
      el("div", { class: "item-body" },
        el("div", {}, el("strong", {}, d.name), self && el("span", { class: "tag" }, "dieses Gerät")),
        el("div", { class: "meta" },
          el("span", {}, platformLabel(d.platform)),
          el("span", {}, d.online ? "online" : "zuletzt " + fmtAgo(d.last_seen)),
          el("span", { title: new Date(d.first_seen).toLocaleString() }, "verbunden seit " + new Date(d.first_seen).toLocaleDateString()))),
      actions));
  }
}

async function renameSelf() {
  const n = await ask({ title: "Gerät umbenennen", value: state.deviceName, ok: "Umbenennen" });
  if (!n || !n.trim()) return;
  state.deviceName = n.trim();
  localStorage.setItem(LS.name, state.deviceName);
  renderWho();
  $("set-device").textContent = state.deviceName;
  const r = await api("PATCH", "/api/v1/devices/self", {});
  state.devices = r.devices;
  renderDevices();
}

async function removeDevice(d) {
  if (!await ask({ title: "Gerät entfernen?", text: `„${d.name}“ verschwindet aus der Liste. Es erscheint wieder, sobald es sich erneut verbindet.`, ok: "Entfernen" })) return;
  try { await api("DELETE", "/api/v1/devices/" + encodeURIComponent(d.id)); } catch (e) { toast(e.message); }
  loadDevices();
}

// ---------- sending ----------

function ttl() { return parseInt($("ttl").value, 10) || 0; }

async function sendText() {
  const text = $("text").value;
  if (!text.trim()) return;
  try {
    const it = await api("POST", "/api/v1/items/text", { text, ttl: ttl() });
    addItem(it);
    $("text").value = "";
    toast("Gesendet");
  } catch (e) { toast(e.message); }
}

$("send-text").addEventListener("click", sendText);
$("text").addEventListener("keydown", (e) => {
  if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) { e.preventDefault(); sendText(); }
});

function uploadFile(file, name) {
  const max = state.me.server.max_file;
  if (file.size > max) { toast(`„${name || file.name}“ ist zu groß (max. ${fmtBytes(max)})`); return; }
  const fname = name || file.name || "datei";
  const bar = el("div");
  const row = el("div", { class: "upload" }, `Lade „${fname}“ hoch …`, el("div", { class: "bar" }, bar));
  $("uploads").append(row);
  const xhr = new XMLHttpRequest();
  xhr.open("POST", `/api/v1/items/file?name=${encodeURIComponent(fname)}&ttl=${ttl()}`);
  xhr.setRequestHeader("Authorization", "Bearer " + state.key);
  xhr.setRequestHeader("X-Device-Id", state.deviceId);
  xhr.setRequestHeader("X-Device-Name", encodeURIComponent(state.deviceName));
  xhr.setRequestHeader("X-Device-Platform", state.platform);
  if (file.type) xhr.setRequestHeader("Content-Type", file.type);
  xhr.upload.onprogress = (e) => { if (e.lengthComputable) bar.style.width = (100 * e.loaded / e.total).toFixed(1) + "%"; };
  xhr.onload = () => {
    row.remove();
    if (xhr.status === 201) { addItem(JSON.parse(xhr.responseText)); toast(`„${fname}“ hochgeladen`); }
    else { let m = xhr.statusText; try { m = JSON.parse(xhr.responseText).error; } catch (_) {} toast("Upload fehlgeschlagen: " + m); }
  };
  xhr.onerror = () => { row.remove(); toast("Upload fehlgeschlagen"); };
  xhr.send(file);
}

$("file").addEventListener("change", (e) => {
  for (const f of e.target.files) uploadFile(f);
  e.target.value = "";
});

const drop = $("drop");
["dragenter", "dragover"].forEach((t) => drop.addEventListener(t, (e) => { e.preventDefault(); drop.classList.add("drag"); }));
["dragleave", "drop"].forEach((t) => drop.addEventListener(t, (e) => { e.preventDefault(); drop.classList.remove("drag"); }));
drop.addEventListener("drop", (e) => { for (const f of e.dataTransfer.files) uploadFile(f); });
// In the docked window the composer is hidden: files can be dropped anywhere.
document.addEventListener("dragover", (e) => { if (state.dock && e.dataTransfer?.types?.includes("Files")) { e.preventDefault(); document.body.classList.add("drag"); } });
document.addEventListener("dragleave", (e) => { if (!e.relatedTarget) document.body.classList.remove("drag"); });
document.addEventListener("drop", (e) => {
  document.body.classList.remove("drag");
  if (!state.dock || drop.contains(e.target)) return;
  e.preventDefault();
  for (const f of e.dataTransfer.files) uploadFile(f);
});

// ---------- dock mode: only the items and the online count (small desktop window) ----------

function applyDock() {
  if (win?.kind === "main") {
    state.dock = false;
    for (const b of document.querySelectorAll(".tabs button")) if (!b.querySelector(".fi")) b.prepend(icon(b.dataset.tab));
    $("set-app").hidden = false;
  }
  document.body.classList.toggle("dock", state.dock);
  $("dock-toggle").replaceChildren(icon("menu"));
  $("dock-add").prepend(icon("plus"));
  if (state.dock) document.querySelector('.tabs button[data-tab="items"]').click();
}

// The full menu (sending, search, devices, settings …) opens as its own big window.
function openFull(tab) {
  const w = Math.min(1040, screen.availWidth - 40), h = Math.min(720, screen.availHeight - 40);
  const left = Math.round((screen.availWidth - w) / 2 + (screen.availLeft || 0));
  const top = Math.round((screen.availHeight - h) / 2 + (screen.availTop || 0));
  const url = location.pathname + "#view=full" + (tab ? "&tab=" + tab : "");
  const win = window.open(url, "hop-full", `popup=yes,width=${w},height=${h},left=${left},top=${top}`);
  if (win) { win.focus(); return; }
  // popup blocked: switch this window instead
  state.dock = false;
  sessionStorage.setItem("hop.view", "full");
  applyDock();
  if (tab) document.querySelector(`.tabs button[data-tab="${tab}"]`)?.click();
}

$("dock-toggle").addEventListener("click", () => native ? nativeSend({ cmd: "menu" }) : openFull());
$("dock-file").addEventListener("change", (e) => { for (const f of e.target.files) uploadFile(f); e.target.value = ""; });

document.addEventListener("paste", (e) => {
  if ($("app").hidden) return;
  const files = [...(e.clipboardData?.files || [])];
  if (files.length) {
    e.preventDefault();
    const stamp = new Date().toISOString().slice(0, 19).replace(/[:T]/g, "-");
    files.forEach((f, i) => {
      const generic = !f.name || f.name === "image.png";
      uploadFile(f, generic ? `Bild-${stamp}${i ? "-" + i : ""}.${(f.type.split("/")[1] || "bin").replace("jpeg", "jpg")}` : f.name);
    });
    return;
  }
  // Pasting text outside the textarea sends it right away.
  const ae = document.activeElement;
  if (!["INPUT", "TEXTAREA", "SELECT"].includes(ae?.tagName) && !ae?.isContentEditable) {
    const text = e.clipboardData?.getData("text/plain");
    if (text) { e.preventDefault(); $("text").value = text; sendText(); }
  }
});

// ---------- tabs ----------

document.querySelectorAll(".tabs button").forEach((b) =>
  b.addEventListener("click", () => {
    document.querySelectorAll(".tabs button").forEach((x) => x.classList.toggle("active", x === b));
    document.querySelectorAll(".tab").forEach((t) => (t.hidden = t.id !== "tab-" + b.dataset.tab));
    $("items-title").hidden = b.dataset.tab !== "items";
    if (b.dataset.tab === "users") loadUsers();
  }));

document.addEventListener("click", (e) => {
  const id = e.target.dataset?.copy;
  if (id) copyText($(id).textContent);
  if (e.target.classList?.contains("secret")) e.target.classList.toggle("show");
});

// ---------- live updates ----------

function setLive(on) {
  state.live = on;
  renderLive();
}

function renderLive() {
  const on = !!state.live;
  $("live").textContent = on ? `${state.online || 0} online` : "offline";
  $("live").title = on ? `${state.online || 0} von ${state.devices.length} Geräten online – klicken für Details` : "Keine Live-Verbindung zum Server";
  $("live").classList.toggle("on", on);
}

$("live").addEventListener("click", () => {
  if (state.dock) return native ? nativeSend({ cmd: "menu", tab: "devices" }) : openFull("devices");
  document.querySelector('.tabs button[data-tab="devices"]').click();
});

// After an update of the server an open page would keep its old look and code. It
// is loaded again, but never while something is being typed, edited or uploaded.
let staleTimer;
async function checkVersion() {
  try {
    const me = await api("GET", "/api/v1/me");
    if (!state.me?.server?.version || me.server.version === state.me.server.version) return;
  } catch { return; }
  clearInterval(staleTimer);
  const reload = () => {
    if (state.editing || $("text").value || $("uploads").children.length || document.querySelector("dialog[open]")) return;
    location.reload();
  };
  staleTimer = setInterval(reload, 5000);
  reload();
}

function connectWS() {
  if (state.ws) { state.ws.onclose = null; state.ws.close(); }
  const proto = location.protocol === "https:" ? "wss:" : "ws:";
  const q = new URLSearchParams({ key: state.key, device: state.deviceId, name: state.deviceName, platform: state.platform });
  const ws = new WebSocket(`${proto}//${location.host}/api/v1/ws?${q}`);
  state.ws = ws;
  ws.onopen = () => {
    state.wsRetry = 0;
    setLive(true);
    loadItems().catch(() => {}); // resync after reconnects
    checkVersion();
  };
  ws.onmessage = (ev) => {
    const m = JSON.parse(ev.data);
    switch (m.type) {
      case "item.added": addItem(m.item); break;
      case "item.updated": updateItem(m.item); break;
      case "items.deleted": removeItems(m.ids); break;
      case "devices": state.devices = m.devices; renderDevices(); break;
    }
  };
  ws.onclose = () => {
    setLive(false);
    const delay = Math.min(30000, 1000 * 2 ** state.wsRetry++);
    setTimeout(async () => {
      try { await api("GET", "/api/v1/me"); connectWS(); }
      catch (e) { if (e.status === 401) showLogin("Der Schlüssel ist nicht mehr gültig."); else ws.onclose(); }
    }, delay);
  };
}

// Refresh relative times every 30 s.
setInterval(() => { if (!$("app").hidden) { refreshTimes(); renderDevices(); } }, 30000);

// ---------- admin: users ----------

async function loadUsers() {
  try {
    const r = await api("GET", "/api/v1/admin/users");
    const ul = $("users");
    ul.textContent = "";
    for (const u of r.users) {
      const self = u.id === state.me.user.id;
      ul.append(el("li", { class: "device" },
        el("div", { class: "item-body" },
          el("div", {}, el("strong", {}, u.name), u.admin && el("span", { class: "tag" }, "Admin"), self && el("span", { class: "tag" }, "du")),
          el("div", { class: "meta" },
            el("span", {}, `${u.devices} Geräte`),
            el("span", {}, `${u.items} Inhalte · ${fmtBytes(u.bytes)}`),
            el("span", {}, "angelegt " + new Date(u.created).toLocaleDateString()),
            el("span", {}, "ID " + u.id))),
        el("div", { class: "actions" },
          el("button", { class: "small ghost", onclick: () => toggleAdmin(u) }, u.admin ? "Admin entziehen" : "Zum Admin"),
          el("button", { class: "small ghost", onclick: () => resetUser(u) }, "Neuer Schlüssel"),
          !self && el("button", { class: "small ghost danger", onclick: () => deleteUser(u) }, "Löschen"))));
    }
  } catch (e) { toast(e.message); }
}

async function showCreatedKey(title, key) {
  $("user-created").hidden = false;
  $("user-created-title").textContent = title;
  $("user-created-key").textContent = key;
  try { $("user-qr").src = URL.createObjectURL(await api("GET", "/api/v1/pair/qr.png?key=" + encodeURIComponent(key))); } catch (_) {}
}

$("user-created-close").addEventListener("click", () => { $("user-created").hidden = true; $("user-created-key").textContent = ""; });

$("user-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  try {
    const u = await api("POST", "/api/v1/admin/users", { name: $("user-name").value, admin: $("user-admin").checked });
    $("user-name").value = "";
    $("user-admin").checked = false;
    showCreatedKey(`Nutzer „${u.name}“ angelegt`, u.key);
    loadUsers();
  } catch (err) { toast(err.message); }
});

async function toggleAdmin(u) {
  try { await api("PATCH", "/api/v1/admin/users/" + u.id, { admin: !u.admin }); loadUsers(); } catch (e) { toast(e.message); }
}

async function resetUser(u) {
  const self = u.id === state.me.user.id;
  if (!await ask({ title: "Neuen Schlüssel erzeugen?", text: `Alle Geräte von „${u.name}“ ${self ? "(auch dieses) " : ""}müssen danach neu verbunden werden.`, ok: "Erzeugen" })) return;
  try {
    const r = await api("POST", `/api/v1/admin/users/${u.id}/reset`);
    if (self) {
      state.key = r.key;
      localStorage.setItem(LS.key, r.key);
      connectWS();
      loadPair();
    }
    showCreatedKey(`Neuer Schlüssel für „${u.name}“`, r.key);
  } catch (e) { toast(e.message); }
}

async function deleteUser(u) {
  if (!await ask({ title: "Nutzer löschen?", text: `„${u.name}“ wird mit allen Inhalten gelöscht.`, ok: "Löschen", danger: true })) return;
  try { await api("DELETE", "/api/v1/admin/users/" + u.id); loadUsers(); } catch (e) { toast(e.message); }
}

// ---------- boot ----------

// The desktop client opens a tab of a page that is already loaded by changing the hash.
window.addEventListener("hashchange", () => {
  const h = new URLSearchParams(location.hash.slice(1));
  if (!h.has("key") && !h.has("tab")) return;
  const changed = (h.has("key") && h.get("key").toLowerCase() !== state.key) || (h.has("name") && h.get("name").slice(0, 60) !== state.deviceName);
  if (changed || !state.me) { location.reload(); return; }
  history.replaceState(null, "", location.pathname);
  if (h.get("tab")) document.querySelector(`.tabs button[data-tab="${CSS.escape(h.get("tab"))}"]`)?.click();
});

(async function boot() {
  // Support links like https://server/#key=<uuid>. The desktop client also passes
  // its own device id/name so the window counts as the same device.
  const h = new URLSearchParams(location.hash.slice(1));
  if (h.has("dock")) sessionStorage.setItem("hop.view", h.get("dock") === "1" ? "dock" : "full");
  if (h.get("view") === "full") sessionStorage.setItem("hop.view", "full");
  if (h.get("flyout") === "1") sessionStorage.setItem("hop.flyout", "1");
  document.body.classList.toggle("flyout", sessionStorage.getItem("hop.flyout") === "1");
  state.dock = sessionStorage.getItem("hop.view") === "dock";
  localStorage.removeItem("wl.dock");
  applyDock();
  const startTab = h.get("tab");
  if (startTab) setTimeout(() => document.querySelector(`.tabs button[data-tab="${CSS.escape(startTab)}"]`)?.click(), 0);
  if (/^[0-9a-fA-F-]{36}$/.test(h.get("key") || "")) {
    state.key = h.get("key").toLowerCase();
    if (/^[A-Za-z0-9_-]{4,64}$/.test(h.get("device") || "")) {
      state.deviceId = h.get("device");
      localStorage.setItem(LS.device, state.deviceId);
    }
    if (h.get("name")) { state.deviceName = h.get("name").slice(0, 60); localStorage.setItem(LS.name, state.deviceName); }
    if (/^[a-z]{2,10}$/.test(h.get("platform") || "")) { state.platform = h.get("platform"); localStorage.setItem(LS.platform, state.platform); }
    if (h.get("device")) localStorage.setItem(LS.key, state.key);
  }
  if (location.hash) history.replaceState(null, "", location.pathname);
  if (!state.key || !state.deviceName) { showLogin(); return; }
  try { await start(); }
  catch (e) { showLogin(e.status === 401 ? "Der Schlüssel ist ungültig." : e.message); }
})();
