"use strict";
// Wurmloch web UI – plain JS, no build step.

const $ = (id) => document.getElementById(id);
const LS = { key: "wl.key", device: "wl.device", name: "wl.name", ttl: "wl.ttl" };

const state = {
  key: localStorage.getItem(LS.key) || "",
  deviceId: localStorage.getItem(LS.device) || "",
  deviceName: localStorage.getItem(LS.name) || "",
  me: null,
  items: [],
  devices: [],
  ws: null,
  wsRetry: 0,
  newIds: new Set(),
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
    "X-Device-Platform": "web",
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

function fmtLeft(d) {
  const s = Math.round((new Date(d).getTime() - Date.now()) / 1000);
  if (s <= 0) return "abgelaufen";
  if (s < 3600) return `noch ${Math.max(1, Math.round(s / 60))} Min.`;
  if (s < 86400 * 2) return `noch ${Math.round(s / 3600)} Std.`;
  return `noch ${Math.round(s / 86400)} Tage`;
}

function fmtDuration(sec) {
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

async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text);
  } catch (_) {
    const ta = el("textarea", {}, text);
    document.body.append(ta);
    ta.select();
    document.execCommand("copy");
    ta.remove();
  }
  toast("In die Zwischenablage kopiert");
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
  if (!confirm("Abmelden? Dieses Gerät wird aus der Liste entfernt.")) return;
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
  $("whoami").textContent = `${state.me.user.name} · ${state.deviceName}`;
  $("tab-users").hidden = !state.me.user.admin;
  setupTTL();
  await Promise.all([loadItems(), loadDevices()]);
  connectWS();
  loadPair();
}

function setupTTL() {
  const sel = $("ttl");
  sel.textContent = "";
  const def = state.me.server.ttl, max = state.me.server.max_ttl;
  const opts = [...new Set([600, 3600, def, 86400, 3 * 86400, 7 * 86400, max])].filter((s) => s <= max).sort((a, b) => a - b);
  const saved = parseInt(localStorage.getItem(LS.ttl) || "0", 10);
  for (const s of opts) sel.append(el("option", { value: s, selected: s === (opts.includes(saved) ? saved : def) }, fmtDuration(s)));
  sel.onchange = () => localStorage.setItem(LS.ttl, sel.value);
}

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
    $("pair-key").textContent = p.key;
    $("pair-link").textContent = p.link;
    const qr = await api("GET", "/api/v1/pair/qr.png");
    $("qr").src = URL.createObjectURL(qr);
  } catch (_) {}
}

function renderItems() {
  const ul = $("items");
  ul.textContent = "";
  $("count-items").textContent = state.items.length;
  $("items-empty").hidden = state.items.length > 0;
  $("clear").hidden = state.items.length === 0;
  const total = state.items.reduce((a, i) => a + i.size, 0);
  $("usage").textContent = state.items.length ? `${state.items.length} Inhalte · ${fmtBytes(total)}` : "";
  for (const it of state.items) ul.append(renderItem(it));
}

function renderItem(it) {
  const isText = it.kind === "text";
  const isImage = !isText && /^image\/(png|jpeg|gif|webp|bmp)$/.test(it.mime);
  const ext = isText ? "TXT" : (it.file_name.split(".").pop() || "").slice(0, 4).toUpperCase() || "FILE";
  const icon = el("div", { class: "item-icon" }, isImage ? el("img", { src: it.download_url + "?inline=1", alt: "", loading: "lazy" }) : ext);

  let body;
  if (isText) {
    const pre = el("pre", { class: "item-text", title: "Klicken zum Aufklappen" }, it.text);
    pre.addEventListener("click", () => pre.classList.toggle("open"));
    body = pre;
  } else {
    body = el("div", { class: "item-file" }, it.file_name);
  }
  const from = it.device_id === state.deviceId ? "von diesem Gerät" : it.device_name ? "von " + it.device_name : "";
  const meta = el("div", { class: "meta" },
    el("span", {}, fmtAgo(it.created)),
    from && el("span", {}, from),
    el("span", {}, isText ? `${it.text.length} Zeichen` : fmtBytes(it.size)),
    el("span", { title: new Date(it.expires).toLocaleString() }, fmtLeft(it.expires)));

  const actions = el("div", { class: "actions" });
  if (isText) {
    actions.append(el("button", { class: "small primary", onclick: () => copyText(it.text) }, "Kopieren"));
  } else {
    actions.append(el("a", { class: "button small primary", href: it.download_url, download: it.file_name }, "Herunterladen"));
    if (isImage && window.ClipboardItem) {
      actions.append(el("button", { class: "small ghost", onclick: () => copyImage(it) }, "Bild kopieren"));
    }
  }
  actions.append(el("button", { class: "small ghost danger", title: "Löschen", onclick: () => deleteItem(it.id) }, "Löschen"));

  const li = el("li", { class: "item" + (state.newIds.has(it.id) ? " new" : "") }, icon, el("div", { class: "item-body" }, body, meta), actions);
  state.newIds.delete(it.id);
  return li;
}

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
  if (!confirm("Alle Inhalte im Wurmloch löschen – auf allen Geräten?")) return;
  try {
    await api("DELETE", "/api/v1/items");
    state.items = [];
    renderItems();
  } catch (e) { toast(e.message); }
});

function renderDevices() {
  const ul = $("devices");
  ul.textContent = "";
  $("count-devices").textContent = state.devices.filter((d) => d.online).length + "/" + state.devices.length;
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
  const n = prompt("Neuer Name für dieses Gerät:", state.deviceName);
  if (!n || !n.trim()) return;
  state.deviceName = n.trim();
  localStorage.setItem(LS.name, state.deviceName);
  $("whoami").textContent = `${state.me.user.name} · ${state.deviceName}`;
  const r = await api("PATCH", "/api/v1/devices/self", {});
  state.devices = r.devices;
  renderDevices();
}

async function removeDevice(d) {
  if (!confirm(`„${d.name}“ aus der Liste entfernen? (Es erscheint wieder, sobald es sich erneut verbindet.)`)) return;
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
  xhr.setRequestHeader("X-Device-Platform", "web");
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
  if (document.activeElement !== $("text") && document.activeElement?.tagName !== "INPUT") {
    const text = e.clipboardData?.getData("text/plain");
    if (text) { e.preventDefault(); $("text").value = text; sendText(); }
  }
});

// ---------- tabs ----------

document.querySelectorAll(".tabs button").forEach((b) =>
  b.addEventListener("click", () => {
    document.querySelectorAll(".tabs button").forEach((x) => x.classList.toggle("active", x === b));
    document.querySelectorAll(".tab").forEach((t) => (t.hidden = t.id !== "tab-" + b.dataset.tab));
    if (b.dataset.tab === "users") loadUsers();
  }));

document.addEventListener("click", (e) => {
  const id = e.target.dataset?.copy;
  if (id) copyText($(id).textContent);
  if (e.target.classList?.contains("secret")) e.target.classList.toggle("show");
});

// ---------- live updates ----------

function setLive(on) {
  $("live").textContent = on ? "live" : "offline";
  $("live").classList.toggle("on", on);
}

function connectWS() {
  if (state.ws) { state.ws.onclose = null; state.ws.close(); }
  const proto = location.protocol === "https:" ? "wss:" : "ws:";
  const q = new URLSearchParams({ key: state.key, device: state.deviceId, name: state.deviceName, platform: "web" });
  const ws = new WebSocket(`${proto}//${location.host}/api/v1/ws?${q}`);
  state.ws = ws;
  ws.onopen = () => {
    state.wsRetry = 0;
    setLive(true);
    loadItems().catch(() => {}); // resync after reconnects
  };
  ws.onmessage = (ev) => {
    const m = JSON.parse(ev.data);
    switch (m.type) {
      case "item.added": addItem(m.item); break;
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
setInterval(() => { if (!$("app").hidden) { renderItems(); renderDevices(); } }, 30000);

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
  if (!confirm(`Neuen Schlüssel für „${u.name}“ erzeugen? Alle Geräte ${self ? "(auch dieses) " : ""}müssen neu verbunden werden.`)) return;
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
  if (!confirm(`Nutzer „${u.name}“ mit allen Inhalten löschen?`)) return;
  try { await api("DELETE", "/api/v1/admin/users/" + u.id); loadUsers(); } catch (e) { toast(e.message); }
}

// ---------- boot ----------

(async function boot() {
  // Support links like https://server/#key=<uuid>
  const m = location.hash.match(/key=([0-9a-fA-F-]{36})/);
  if (m) {
    state.key = m[1].toLowerCase();
    history.replaceState(null, "", location.pathname);
  }
  if (!state.key || !state.deviceName) { showLogin(); return; }
  try { await start(); }
  catch (e) { showLogin(e.status === 401 ? "Der Schlüssel ist ungültig." : e.message); }
})();
