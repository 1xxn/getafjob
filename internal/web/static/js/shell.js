// ts/worker.ts
var types = window.trustedTypes;
var policy = types?.createPolicy("worker", { createScriptURL: () => "/sw.js" });
function registerWorker() {
  return navigator.serviceWorker.register(policy ? policy.createScriptURL("") : "/sw.js", { scope: "/" });
}

// ts/push.ts
function urlBase64ToUint8Array(base64String) {
  const padding = "=".repeat((4 - base64String.length % 4) % 4);
  const base64 = (base64String + padding).replace(/-/g, "+").replace(/_/g, "/");
  const raw = atob(base64);
  const out = new Uint8Array(raw.length);
  for (let i = 0; i < raw.length; i++) {
    out[i] = raw.charCodeAt(i);
  }
  return out;
}
async function enablePush() {
  if (!("serviceWorker" in navigator) || !("PushManager" in window)) return false;
  const reg = await registerWorker();
  const keyRes = await fetch("/push/key");
  if (!keyRes.ok) return false;
  const { publicKey } = await keyRes.json();
  if (!publicKey) return false;
  const sub = await reg.pushManager.subscribe({
    userVisibleOnly: true,
    applicationServerKey: urlBase64ToUint8Array(publicKey)
  });
  const res = await fetch("/push/subscribe", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(sub.toJSON())
  });
  return res.ok;
}
var PUSH_LATER = "push-later";
function offerPush() {
  const able = "serviceWorker" in navigator && "PushManager" in window && "Notification" in window;
  const open = able && Notification.permission === "default" && localStorage.getItem(PUSH_LATER) === null;
  document.documentElement.toggleAttribute("data-offer-push", open);
}
document.addEventListener("click", (e) => {
  const at = e.target;
  if (at.closest("[data-push-later]")) {
    localStorage.setItem(PUSH_LATER, "1");
    offerPush();
    return;
  }
  const push = at.closest("[data-push]");
  if (!push) return;
  enablePush().then(
    (on) => {
      const label = push.querySelector("span");
      if (on && label) label.textContent = push.dataset.done ?? "";
    },
    () => void 0
    // denied or cut off: the button stays, the user can try again
  );
});
document.addEventListener("htmx:after:settle", offerPush);
offerPush();

// ts/setup.ts
var drop = () => document.querySelector("form[data-cv-form]");
function mark(step, state) {
  const li = document.querySelector(`[data-read="${step}"]`);
  li?.classList.toggle("step-now", state === "now");
  li?.classList.toggle("step-done", state === "done");
}
function send(form, file) {
  const reading = document.querySelector("[data-reading]");
  const percent = document.querySelector("[data-read-percent]");
  const problem = document.querySelector("[data-read-error]");
  const fail = (text) => {
    form.hidden = false;
    form.reset();
    if (reading) reading.hidden = true;
    if (problem) {
      problem.textContent = text;
      problem.hidden = false;
    }
  };
  if (problem) problem.hidden = true;
  if (reading) reading.hidden = false;
  form.hidden = true;
  mark("send", "now");
  mark("read", "");
  const body = new FormData();
  body.append("file", file);
  const req = new XMLHttpRequest();
  req.open("POST", form.action);
  req.setRequestHeader("Accept", "application/json");
  req.responseType = "json";
  req.upload.onprogress = (e) => {
    if (e.lengthComputable && percent) percent.textContent = Math.round(e.loaded / e.total * 100) + " %";
  };
  req.upload.onload = () => {
    if (percent) percent.textContent = "";
    mark("send", "done");
    mark("read", "now");
  };
  req.onload = () => {
    const answer = req.response;
    if (req.status === 200 && answer?.next) {
      mark("read", "done");
      mark("compare", "now");
      location.assign(answer.next);
      return;
    }
    fail(answer?.error ?? form.dataset.failed ?? "");
  };
  req.onerror = () => fail(form.dataset.failed ?? "");
  req.send(body);
}
document.addEventListener("change", (e) => {
  const input = e.target;
  const form = drop();
  const file = input.files?.[0];
  if (!form || input.form !== form || !file) return;
  send(form, file);
});
for (const type of ["dragover", "dragleave", "drop"]) {
  document.addEventListener(type, (e) => {
    const form = drop();
    if (!form || form.hidden) return;
    e.preventDefault();
    form.querySelector("[data-drop]")?.classList.toggle("drop-over", type === "dragover");
    const file = e.dataTransfer?.files[0];
    if (type === "drop" && file) send(form, file);
  });
}

// ts/shell.ts
var html = document.documentElement;
var lastMain = null;
var skippedTransition = /* @__PURE__ */ new Set(["AbortError", "InvalidStateError"]);
var startViewTransition = document.startViewTransition?.bind(document);
if (startViewTransition) {
  document.startViewTransition = ((arg) => {
    const vt = startViewTransition(arg);
    const skipped = (err) => {
      if (!(err instanceof DOMException && skippedTransition.has(err.name))) throw err;
    };
    vt.ready.catch(skipped);
    vt.finished.catch(skipped);
    vt.updateCallbackDone.catch(skipped);
    return vt;
  });
}
function isPageSwap(e) {
  const ctx = e.detail?.ctx;
  return ctx?.target === document.body;
}
document.addEventListener("htmx:before:request", (e) => {
  if (isPageSwap(e)) html.classList.add("is-navigating");
});
document.addEventListener("htmx:finally:request", () => html.classList.remove("is-navigating"));
function hashField() {
  const named = document.querySelector("#main [data-focus-field]")?.dataset.focusField;
  const id = decodeURIComponent(location.hash.slice(1)) || named || "";
  const el = id ? document.getElementById(id) : null;
  return el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement || el instanceof HTMLSelectElement ? el : null;
}
function focusHashField() {
  const field = hashField();
  if (!field) return false;
  field.focus({ preventScroll: true });
  requestAnimationFrame(() => field.scrollIntoView({ block: "center" }));
  return true;
}
addEventListener("hashchange", focusHashField);
focusHashField();
function afterPage() {
  const main = document.getElementById("main");
  if (!main || main === lastMain) return;
  const first = lastMain === null;
  lastMain = main;
  if (first) {
    focusHashField();
    return;
  }
  const heading = main.querySelector("h1");
  if (heading && !heading.hasAttribute("tabindex")) heading.tabIndex = -1;
  if (!focusHashField()) {
    (heading ?? main).focus({ preventScroll: true });
    window.scrollTo({ top: 0 });
  }
  const announcer = document.getElementById("route-announcer");
  if (announcer) {
    announcer.textContent = "";
    window.setTimeout(() => {
      announcer.textContent = heading?.textContent?.trim() || document.title;
    }, 50);
  }
}
document.addEventListener("htmx:after:settle", afterPage);
var editing = "";
document.addEventListener("htmx:before:swap", () => {
  editing = document.activeElement?.closest("li[id], section[id]")?.id ?? "";
});
document.addEventListener("htmx:after:settle", () => {
  if (!editing) return;
  const part = document.getElementById(editing);
  editing = "";
  if (!part || part.contains(document.activeElement)) return;
  const form = part.querySelector("form");
  const to = form?.querySelector('input:not([type="hidden"]):not([hidden]), select, textarea:not([hidden])') ?? part.querySelector("a, button");
  to?.focus({ preventScroll: !form });
});
var read = /* @__PURE__ */ new Map();
var backTo;
document.addEventListener("scroll", () => read.set(location.href, scrollY), { passive: true });
window.addEventListener("popstate", () => {
  backTo = read.get(location.href);
});
document.addEventListener("htmx:after:settle", () => {
  if (backTo === void 0) return;
  scrollTo({ top: backTo, behavior: "instant" });
  backTo = void 0;
});
document.addEventListener("change", (e) => {
  var _a;
  const input = e.target;
  if (e.target instanceof HTMLSelectElement && e.target.form?.hasAttribute("data-autosubmit")) e.target.form.requestSubmit();
  if (input.type !== "file") return;
  const out = input.parentElement?.querySelector("[data-file-name]");
  if (out) {
    (_a = out.dataset).empty ?? (_a.empty = out.textContent ?? "");
    out.textContent = input.files?.[0]?.name ?? out.dataset.empty;
  }
  const form = input.form;
  if (input.files?.length && form?.hasAttribute("data-autosubmit")) {
    form.dataset.sending = "";
    form.requestSubmit();
  }
});
document.addEventListener("click", (e) => {
  const btn = e.target.closest?.("[data-copy]");
  const field = btn && document.getElementById(btn.dataset.copy || "");
  if (!(field instanceof HTMLInputElement || field instanceof HTMLTextAreaElement)) return;
  const done = () => {
    const announcer = document.getElementById("route-announcer");
    const label = btn.querySelector("span");
    if (announcer && btn.dataset.copied) announcer.textContent = btn.dataset.copied;
    if (label && btn.dataset.copied) label.textContent = btn.dataset.copied;
  };
  const select = () => {
    field.focus();
    field.select();
  };
  if (!navigator.clipboard) return select();
  navigator.clipboard.writeText(field.value).then(done, select);
});
var confirmed = null;
document.addEventListener(
  "submit",
  (e) => {
    const form = e.target;
    let text = e.submitter?.dataset.confirm || form.dataset.confirm;
    if (!text && !form.hasAttribute("data-dirty") && dirty()) {
      text = document.querySelector("[data-t-unsaved]")?.dataset.tUnsaved ?? "";
    }
    if (!text || confirmed === form) {
      confirmed = null;
      return;
    }
    const dialog = document.getElementById("confirm-dialog");
    const body = document.getElementById("confirm-text");
    const ok = dialog?.querySelector("[data-confirm-ok]");
    if (!dialog || !body || !ok) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    const submitter = e.submitter;
    body.textContent = text;
    ok.onclick = () => {
      dialog.close();
      for (const f of document.querySelectorAll("form[data-dirty]")) delete f.dataset.dirty;
      confirmed = form;
      form.requestSubmit(submitter instanceof HTMLButtonElement ? submitter : void 0);
    };
    dialog.showModal();
  },
  true
);
function dirty() {
  return !!document.querySelector("form[data-dirty-guard][data-dirty]");
}
document.addEventListener("input", (e) => {
  const form = e.target.closest?.("form[data-dirty-guard]");
  if (form) form.dataset.dirty = "1";
});
document.addEventListener("submit", (e) => {
  delete e.target.dataset.dirty;
});
window.addEventListener("beforeunload", (e) => {
  if (dirty()) e.preventDefault();
});
var running = /* @__PURE__ */ new Set();
var leaving = false;
window.addEventListener("beforeunload", () => {
  if (!dirty()) leaving = true;
});
window.addEventListener("pageshow", () => {
  leaving = false;
});
document.addEventListener("htmx:before:request", (e) => {
  if (leaving) {
    e.preventDefault();
    return;
  }
  const ctx = e.detail?.ctx;
  if (ctx) running.add(ctx);
});
document.addEventListener("htmx:finally:request", (e) => {
  const ctx = e.detail?.ctx;
  if (ctx) running.delete(ctx);
});
var abortRunning = () => {
  for (const ctx of running) ctx.request?.abort?.();
  running.clear();
};
window.addEventListener("beforeunload", abortRunning);
window.addEventListener("pagehide", abortRunning);
document.addEventListener(
  "click",
  (e) => {
    const link = e.target.closest?.("a[href]");
    if (!link || !dirty() || link.getAttribute("href")?.startsWith("#")) return;
    const dialog = document.getElementById("confirm-dialog");
    const body = document.getElementById("confirm-text");
    const ok = dialog?.querySelector("[data-confirm-ok]");
    if (!dialog || !body || !ok) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    body.textContent = document.querySelector("[data-t-unsaved]")?.dataset.tUnsaved ?? "";
    ok.onclick = () => {
      dialog.close();
      for (const f of document.querySelectorAll("form[data-dirty]")) delete f.dataset.dirty;
      link.click();
    };
    dialog.showModal();
  },
  true
);
document.addEventListener("htmx:before:request", (e) => {
  const el = e.detail?.ctx?.sourceElement;
  if (!el?.matches("[data-live]")) return;
  const at = document.activeElement;
  const steering = at instanceof HTMLCanvasElement && at.closest("[data-live-view]")?.dataset.mode === "interactive";
  const busy = el.contains(at) && (steering || at?.matches("input, textarea, select"));
  if (busy || el.querySelector("form[data-dirty], details[open]")) e.preventDefault();
});
document.addEventListener("input", (e) => {
  const form = e.target.closest?.("[data-live] form");
  if (form) form.dataset.dirty = "1";
});
var answerOf = (e) => e.detail?.ctx;
document.addEventListener("htmx:after:request", (e) => {
  const ctx = answerOf(e);
  if (!ctx?.response || !/^<!doctype html><html[^>]* data-public/i.test(ctx.text ?? "")) return;
  e.preventDefault();
  leaving = true;
  location.assign(ctx.response.raw.url);
});
function say(kind) {
  const region = document.getElementById("toasts");
  const el = document.querySelector(`template[data-toast="${kind}"]`)?.content.firstElementChild?.cloneNode(true);
  if (!region || !(el instanceof HTMLElement)) return;
  hush(kind);
  el.dataset.kind = kind;
  region.append(el);
}
function hush(kind) {
  document.querySelector(`#toasts [data-kind="${kind}"]`)?.remove();
}
var byItself = (ctx) => !!ctx?.sourceElement?.matches("[data-live], #run");
document.addEventListener("htmx:error", (e) => {
  const ctx = answerOf(e);
  if (!ctx?.request || ctx.response || leaving || byItself(ctx)) return;
  say("offline");
});
document.addEventListener("htmx:response:error", (e) => {
  const ctx = answerOf(e);
  if (ctx?.response?.headers.get("HX-Reswap") === "none" && !byItself(ctx)) say("failed");
});
document.addEventListener("htmx:after:swap", () => hush("offline"));
window.addEventListener("offline", () => say("offline"));
window.addEventListener("online", () => hush("offline"));
if ("serviceWorker" in navigator) {
  window.addEventListener("load", () => void registerWorker().catch(() => void 0));
}
document.addEventListener("click", (e) => {
  e.target.closest("[data-dismiss]")?.closest(".ui-toast")?.remove();
});
lastMain = document.getElementById("main");
document.addEventListener("keydown", (e) => {
  const f = e.target;
  if (!(f instanceof HTMLTextAreaElement) || !f.matches("[data-points]") || e.isComposing || e.ctrlKey || e.metaKey || e.altKey) return;
  const start = f.value.lastIndexOf("\n", f.selectionStart - 1) + 1;
  if (e.key === "Enter" && !e.shiftKey) {
    e.preventDefault();
    if (f.value.slice(start, f.selectionStart).trim() === "•") f.setRangeText("", start, f.selectionStart, "end");
    else f.setRangeText("\n• ", f.selectionStart, f.selectionEnd, "end");
    f.dispatchEvent(new Event("input", { bubbles: true }));
  } else if (e.key.length === 1 && f.value === "") {
    f.setRangeText("• ", 0, 0, "end");
  }
});
