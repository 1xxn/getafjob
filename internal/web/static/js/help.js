// ts/help.ts
function ask(method, url, part, body) {
  return new Promise((resolve, reject) => {
    const x = new XMLHttpRequest();
    x.open(method, url);
    x.responseType = "document";
    x.setRequestHeader("X-Help", part);
    x.setRequestHeader("X-Help-Page", location.pathname);
    x.onload = () => resolve({ status: x.status, url: x.responseURL || url, doc: x.responseXML });
    x.onerror = () => reject(new Error("network"));
    x.send(body);
  });
}
function fill(el, a) {
  el.replaceChildren(...Array.from(a.doc?.body.childNodes ?? [], (n) => document.importNode(n, true)));
}
var ok = (a) => (a.status < 400 || a.status === 422) && !!a.doc?.body.firstElementChild;
var kept = "help";
var home = "/help";
var panel = () => document.querySelector("dialog#help");
var view = () => document.querySelector("[data-help-view]");
var phone = matchMedia("(max-width: 51.99rem)");
var opener = null;
var turn = 0;
async function show(url, focus = true, body) {
  const el = view();
  if (!el) return;
  const mine = ++turn;
  el.setAttribute("aria-busy", "true");
  let a = null;
  try {
    a = await ask(body ? "POST" : "GET", url, "panel", body);
  } catch {
    a = null;
  }
  if (mine !== turn) return;
  el.removeAttribute("aria-busy");
  if (!a || !ok(a) || !new URL(a.url).pathname.startsWith(home)) {
    if (a && !new URL(a.url).pathname.startsWith(home)) return location.assign(a.url);
    const p = document.createElement("p");
    p.className = "help-none";
    p.setAttribute("role", "alert");
    p.textContent = el.dataset.failed ?? "";
    if (body) el.prepend(p);
    else el.replaceChildren(p);
    return;
  }
  fill(el, a);
  const at = new URL(a.url);
  if (a.status !== 422) sessionStorage.setItem(kept, at.pathname + at.search);
  const title = document.getElementById("help-title");
  if (title) title.textContent = el.querySelector("[data-help-name]")?.dataset.helpName ?? "";
  document.querySelector("[data-help-back]")?.toggleAttribute("hidden", at.pathname === home);
  chat();
  el.scrollTop = 0;
  if (!focus) return;
  const field = el.querySelector('[role="alert"], .help-form textarea, .chat-form textarea');
  (phone.matches && !body ? title : field ?? title)?.focus();
}
function open(url, focus = true) {
  const d = panel();
  if (!d) return;
  if (!d.open) {
    if (phone.matches) d.showModal();
    else d.show();
  }
  document.documentElement.classList.add("help-on");
  void show(url, focus);
}
function close() {
  sessionStorage.removeItem(kept);
  turn++;
  panel()?.close();
  document.documentElement.classList.remove("help-on");
  leave();
  view()?.replaceChildren();
  opener?.focus();
}
document.addEventListener(
  "click",
  (e) => {
    const t = e.target;
    if (e.defaultPrevented || e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
    if (t.closest?.("[data-help-close]")) return close();
    if (t.closest?.("[data-help-back]")) return void show(home);
    const link = t.closest?.("a[href]");
    if (!link || !panel()) return;
    if (link.hasAttribute("data-help")) {
      e.preventDefault();
      e.stopImmediatePropagation();
      if (panel()?.open && link.classList.contains("help-open")) return close();
      opener = link;
      const url = link.getAttribute("href") ?? home;
      return open(url === home ? unread() ? "/help/messages" : home : url);
    }
    if (!link.closest("dialog#help")) return;
    const to = new URL(link.href);
    if (link.target || to.origin !== location.origin) return;
    if (to.pathname === home || to.pathname.startsWith(home + "/")) {
      e.preventDefault();
      e.stopImmediatePropagation();
      void show(to.pathname + to.search);
    } else if (phone.matches) {
      close();
    }
  },
  true
);
document.addEventListener("keydown", (e) => {
  if (e.key === "Escape" && panel()?.open && panel()?.contains(document.activeElement)) {
    e.preventDefault();
    close();
  }
});
document.addEventListener("close", (e) => {
  if (e.target === panel() && document.documentElement.classList.contains("help-on")) close();
}, true);
document.addEventListener(
  "submit",
  (e) => {
    const form = e.target;
    const by = e.submitter;
    const inChat = form.matches("[data-chat-form], [data-chat-act]");
    if (!inChat && !form.closest("dialog#help")) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    if (inChat) return void send(form, by);
    if (form.method === "get") return;
    const data = new FormData(form, by);
    if (by) by.disabled = true;
    void show(form.getAttribute("action") ?? home, true, data).finally(() => by && (by.disabled = false));
  },
  true
);
var typing = 0;
document.addEventListener("input", (e) => {
  const field = e.target;
  if (!field.matches?.("[data-help-search]")) return;
  window.clearTimeout(typing);
  typing = window.setTimeout(async () => {
    const out = field.closest(".help-home, .help-public")?.querySelector("[data-help-results]");
    const q = field.value.trim();
    try {
      const a = await ask("GET", home + (q ? "?q=" + encodeURIComponent(q) : ""), "results");
      if (out && ok(a) && field.value.trim() === q) fill(out, a);
    } catch {
    }
  }, 180);
});
var room = () => document.querySelector("dialog#help[open] [data-chat]") ?? document.querySelector("main [data-chat]");
var stream = null;
var hush = 0;
var told = 0;
var atEnd = (log) => log.scrollHeight - log.scrollTop - log.clientHeight < 60;
var toEnd = (log) => {
  log.scrollTop = log.scrollHeight;
};
function chat() {
  const el = room();
  if (!el) return leave();
  const log = el.querySelector("[data-chat-log]");
  if (log) {
    toEnd(log);
    for (const img of log.querySelectorAll("img")) img.addEventListener("load", () => toEnd(log), { once: true });
  }
  seen();
  const own = el.dataset.chatEvents;
  if (own && !stream) {
    stream = new EventSource(own);
    stream.addEventListener("support", (e) => heard(JSON.parse(e.data)));
    stream.addEventListener("open", () => void refresh());
  }
}
function leave() {
  stream?.close();
  stream = null;
}
var post = (url) => fetch(url, { method: "POST", headers: { "X-Help": "panel" } }).catch(() => void 0);
function seen() {
  const el = room();
  if (el && document.visibilityState === "visible") void post(el.dataset.chat + "/read").then(() => count(false));
}
var running = null;
var again = false;
function refresh() {
  if (running) {
    again = true;
    return running;
  }
  running = (async () => {
    do {
      again = false;
      const el = room();
      if (!el) return;
      const a = await ask("GET", el.dataset.chat ?? "", "panel").catch(() => null);
      const next = a && ok(a) ? a.doc?.querySelector("[data-chat]") : null;
      if (next && el.isConnected) merge(el, next);
    } while (again);
  })().finally(() => {
    running = null;
  });
  return running;
}
function merge(el, next) {
  const log = el.querySelector("[data-chat-log]");
  const fresh = next.querySelector("[data-chat-log]");
  if (log && fresh) {
    const stay = atEnd(log);
    const have = new Map(Array.from(log.children, (li) => [li.dataset.id, li]));
    const before = log.children.length;
    for (const li of Array.from(fresh.children)) {
      const old = have.get(li.dataset.id);
      if (!old) log.append(document.importNode(li, true));
      else if (!old.isEqualNode(li)) old.replaceWith(document.importNode(li, true));
    }
    if (stay || log.children.length === before) toEnd(log);
    if (log.children.length > before) el.querySelector("[data-chat-typing]")?.setAttribute("hidden", "");
  }
  for (const part of ["top", "end"]) {
    const old = el.querySelector(`[data-chat-part="${part}"]`);
    const now = next.querySelector(`[data-chat-part="${part}"]`);
    if (old && now && !old.isEqualNode(now)) old.replaceWith(document.importNode(now, true));
  }
  const solve = el.querySelector(".chat-solve");
  const nowSolve = next.querySelector(".chat-solve");
  if (solve && !nowSolve) solve.remove();
  if (!solve && nowSolve) el.append(document.importNode(nowSolve, true));
}
async function send(form, by) {
  const el = form.closest("[data-chat]");
  if (!el || form.dataset.sending) return;
  const text = form.querySelector("textarea");
  const files = form.querySelector('input[type="file"]');
  if (text && !text.value.trim() && !files?.files?.length) return text.focus();
  const data = new FormData(form, by);
  form.dataset.sending = "1";
  let a = null;
  try {
    a = await ask("POST", form.getAttribute("action") ?? "", "panel", data);
  } catch {
    a = null;
  }
  delete form.dataset.sending;
  if (form.hasAttribute("data-chat-act")) return void refresh();
  form.querySelector(".chat-problem")?.remove();
  const problem = a?.doc?.querySelector(".chat-problem");
  if (!a || !ok(a) || problem) {
    const p = document.createElement("p");
    p.className = "chat-problem";
    p.setAttribute("role", "alert");
    p.textContent = problem?.textContent ?? view()?.dataset.failed ?? "";
    form.prepend(p);
    return;
  }
  form.reset();
  names(files);
  const next = a.doc?.querySelector("[data-chat]");
  if (next) merge(el, next);
  const log = el.querySelector("[data-chat-log]");
  if (log) toEnd(log);
  text?.focus();
}
document.addEventListener("keydown", (e) => {
  const text = e.target;
  if (e.key !== "Enter" || e.shiftKey || e.isComposing || !text.matches?.(".chat-form textarea")) return;
  if (!matchMedia("(pointer: fine)").matches) return;
  e.preventDefault();
  text.closest("form")?.requestSubmit();
});
document.addEventListener("input", (e) => {
  if (!e.target.matches?.(".chat-form textarea") || Date.now() - told < 3e3) return;
  told = Date.now();
  const el = room();
  if (el) void post(el.dataset.chat + "/typing");
});
function names(input) {
  var _a;
  const out = input?.closest(".chat-files")?.querySelector("[data-chat-names]");
  if (!input || !out) return;
  (_a = out.dataset).empty ?? (_a.empty = out.textContent ?? "");
  out.textContent = Array.from(input.files ?? [], (f) => f.name).join(", ") || out.dataset.empty;
}
document.addEventListener("change", (e) => {
  const input = e.target;
  if (input.matches?.("[data-chat-files]")) names(input);
});
function heard(ev) {
  const el = room();
  const here = !!el && (el.dataset.chat?.includes(ev.app) || !!el.dataset.chatEvents);
  if (ev.event === "typing") {
    const other = el?.dataset.chatSide === "desk" ? "customer" : "desk";
    const note = here && ev.from === other ? el?.querySelector("[data-chat-typing]") : null;
    note?.removeAttribute("hidden");
    window.clearTimeout(hush);
    hush = window.setTimeout(() => document.querySelector("[data-chat-typing]")?.setAttribute("hidden", ""), 6e3);
    return;
  }
  if (here || ev.event === "here") void refresh().then(() => ev.event === "message" && here && seen());
  if (ev.event === "message" && ev.from === "desk" && !here) count(true);
}
document.addEventListener("getafjob:support", (e) => heard(e.detail));
var unread = () => !document.querySelector("[data-help-new]")?.hasAttribute("hidden");
function count(on) {
  document.querySelector("[data-help-new]")?.toggleAttribute("hidden", !on);
}
document.addEventListener("visibilitychange", () => {
  if (document.visibilityState === "visible" && room()) void refresh().then(seen);
});
var main = null;
function begin() {
  const now = document.getElementById("main");
  if (now === main) return;
  main = now;
  document.documentElement.classList.remove("help-on");
  leave();
  const url = sessionStorage.getItem(kept);
  if (url && panel() && !phone.matches && !location.pathname.startsWith(home)) open(url, false);
  else chat();
}
document.addEventListener("htmx:after:settle", begin);
begin();
