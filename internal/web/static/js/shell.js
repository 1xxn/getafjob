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
document.addEventListener(
  "toggle",
  (e) => {
    const dialog = e.target;
    if (!(dialog instanceof HTMLDialogElement) || !dialog.open || dialog.querySelector("[autofocus]")) return;
    const field = dialog.querySelector(
      '.ui-dialog-body :is(input:not([type="hidden"]), textarea, select):not(:disabled)'
    );
    field?.focus();
  },
  true
);
var countTimer = 0;
async function refreshCounts() {
  const res = await fetch("/shell/counts", { headers: { Accept: "application/json" } });
  if (!res.ok) return;
  const counts = await res.json();
  for (const el of document.querySelectorAll("[data-count]")) {
    const n = counts[el.dataset.count ?? ""] ?? 0;
    el.textContent = String(n);
    el.hidden = n === 0;
  }
}
document.body.addEventListener("getafjob:app", () => {
  window.clearTimeout(countTimer);
  countTimer = window.setTimeout(() => refreshCounts().catch(() => void 0), 400);
});
document.addEventListener("change", (e) => {
  var _a;
  const input = e.target;
  if (!input.classList?.contains("ui-file-input")) return;
  const out = input.parentElement?.querySelector("[data-file-name]");
  if (!out) return;
  (_a = out.dataset).empty ?? (_a.empty = out.textContent ?? "");
  out.textContent = input.files?.[0]?.name ?? out.dataset.empty;
  const form = input.form;
  if (input.files?.length && form?.hasAttribute("data-autosubmit")) {
    form.dataset.sending = "";
    form.requestSubmit();
  }
});
document.addEventListener("click", (e) => {
  const btn = e.target.closest?.("[data-copy]");
  const field = btn && document.getElementById(btn.dataset.copy || "");
  if (!(field instanceof HTMLInputElement)) return;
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
  const busy = el.contains(document.activeElement) && document.activeElement?.matches("input, textarea, select, canvas");
  if (busy || el.querySelector("form[data-dirty], details[open]")) e.preventDefault();
});
document.addEventListener("input", (e) => {
  const form = e.target.closest?.("[data-live] form");
  if (form) form.dataset.dirty = "1";
});
var roomForPanel = matchMedia("(min-width: 68.76rem)");
document.addEventListener("click", (e) => {
  const link = e.target.closest?.("[data-panel-link]");
  if (!link) return;
  if (!roomForPanel.matches) {
    e.stopImmediatePropagation();
    return;
  }
  for (const a of document.querySelectorAll("[data-panel-link][aria-current]")) a.removeAttribute("aria-current");
  link.setAttribute("aria-current", "true");
}, true);
document.addEventListener("click", (e) => {
  e.target.closest("[data-dismiss]")?.closest(".ui-toast")?.remove();
});
lastMain = document.getElementById("main");
