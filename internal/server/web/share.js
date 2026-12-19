for (const t of document.querySelectorAll("time[datetime]")) {
  t.textContent = new Date(t.dateTime).toLocaleString("de-DE", { dateStyle: "medium", timeStyle: "short" }) + " Uhr";
}
const copy = document.getElementById("copy");
if (copy) {
  copy.addEventListener("click", async () => {
    const text = document.getElementById("text").textContent;
    try {
      await navigator.clipboard.writeText(text);
    } catch {
      const r = document.createRange();
      r.selectNodeContents(document.getElementById("text"));
      getSelection().removeAllRanges();
      getSelection().addRange(r);
      document.execCommand("copy");
    }
    copy.textContent = "Kopiert ✓";
    setTimeout(() => (copy.textContent = "Kopieren"), 1500);
  });
}
