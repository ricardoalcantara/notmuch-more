// notmuch-more: keyboard shortcuts, theme toggle, row clicks, "Older" load-more.
// Everything works without this file; it only adds convenience.
(() => {
  "use strict";
  const root = document.documentElement;
  const $ = (sel, el = document) => el.querySelector(sel);

  // Theme: the server reads the cookie, so the first paint is already right.
  function toggleTheme() {
    const light = root.classList.contains("dark");
    root.classList.toggle("dark", !light);
    root.classList.toggle("light", light);
    document.cookie = "theme=" + (light ? "light" : "dark") + "; path=/; max-age=31536000; samesite=lax";
  }
  $("#theme-toggle")?.addEventListener("click", toggleTheme);

  const rows = () => [...document.querySelectorAll("#rows .row")];
  let cur = rows().findIndex((r) => r.classList.contains("sel"));

  function select(i) {
    const rs = rows();
    if (!rs.length) return;
    cur = Math.max(0, Math.min(rs.length - 1, i));
    rs.forEach((r) => r.classList.remove("kbd"));
    rs[cur].classList.add("kbd");
    rs[cur].scrollIntoView({ block: "nearest" });
  }
  function open(i) {
    const a = rows()[i]?.querySelector("a.open");
    if (a) location.href = a.href;
  }

  document.addEventListener("keydown", (e) => {
    if (e.ctrlKey || e.metaKey || e.altKey || e.isComposing) return;
    const t = e.target;
    if (t instanceof Element && t.closest("input, textarea, select, [contenteditable]")) {
      if (e.key === "Escape") t.blur();
      return;
    }
    switch (e.key) {
      case "/": {
        const q = $("#q");
        if (q) { e.preventDefault(); q.focus(); q.select(); }
        break;
      }
      case "j": select(cur + 1); break;
      case "k": select(cur < 0 ? 0 : cur - 1); break;
      case "Enter":
        if (cur >= 0 && (t === document.body || t === root)) { e.preventDefault(); open(cur); }
        break;
      case "Escape": {
        document.querySelectorAll("details[open].menu, details[open].help").forEach((d) => d.removeAttribute("open"));
        const u = new URL(location.href);
        if (u.searchParams.has("t")) {
          u.searchParams.delete("t");
          u.searchParams.delete("text");
          u.hash = "";
          location.href = u.toString();
        }
        break;
      }
      case "t": toggleTheme(); break;
    }
  });

  // Clicking anywhere on a row opens it (links inside the row keep their own target).
  document.addEventListener("click", (e) => {
    const row = e.target instanceof Element && e.target.closest("#rows .row");
    if (!row || e.target.closest("a, button")) return;
    const a = row.querySelector("a.open");
    if (a) location.href = a.href;
  });

  // "Older →" appends the next page instead of navigating (falls back to navigation).
  document.addEventListener("click", async (e) => {
    const a = e.target instanceof Element && e.target.closest("a#older");
    if (!a || e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey) return;
    e.preventDefault();
    a.textContent = "Loading…";
    try {
      const u = new URL(a.href);
      u.searchParams.set("partial", "1");
      const res = await fetch(u, { credentials: "same-origin" });
      if (!res.ok) throw new Error(String(res.status));
      const doc = new DOMParser().parseFromString(await res.text(), "text/html");
      const list = $("#rows");
      doc.querySelectorAll("#rows .row").forEach((r) => list.appendChild(document.importNode(r, true)));
      const pager = doc.querySelector("#pager");
      if (pager) {
        // Keep "Newest" from the current page; take "Older" from the new one.
        const older = pager.querySelector("#older");
        const old = $("#older");
        if (older) old.replaceWith(document.importNode(older, true));
        else old.remove();
      }
    } catch {
      location.href = a.href;
    }
  });
})();
