// ts/events.ts
var retryFirst = 5e3;
var retryLast = 6e4;
var wait = retryFirst;
var before = false;
function initEvents() {
  if (!("EventSource" in window) || !document.body.dataset.events) return;
  const source = new EventSource("/events");
  let left = false;
  source.addEventListener("open", () => {
    wait = retryFirst;
  });
  source.addEventListener("error", () => {
    if (left || source.readyState !== EventSource.CLOSED) return;
    left = true;
    setTimeout(initEvents, wait);
    wait = Math.min(wait * 2, retryLast);
  });
  source.addEventListener("app", (e) => {
    let ev;
    try {
      ev = JSON.parse(e.data);
    } catch {
      return;
    }
    document.body.dispatchEvent(new CustomEvent("getafjob:app", { detail: ev }));
  });
  source.addEventListener("jobs", (e) => {
    let detail = null;
    try {
      detail = JSON.parse(e.data);
    } catch {
      return;
    }
    document.body.dispatchEvent(new CustomEvent("getafjob:jobs", { detail }));
  });
  source.addEventListener("support", (e) => {
    let detail = null;
    try {
      detail = JSON.parse(e.data);
    } catch {
      return;
    }
    document.body.dispatchEvent(new CustomEvent("getafjob:support", { detail, bubbles: true }));
  });
  source.addEventListener("open", () => {
    if (before) document.body.dispatchEvent(new CustomEvent("getafjob:support", { detail: { app: "", event: "here", from: "" }, bubbles: true }));
    before = true;
  });
  window.addEventListener("pagehide", () => {
    left = true;
    source.close();
  });
}
if (document.readyState === "loading") {
  document.addEventListener("DOMContentLoaded", initEvents);
} else {
  initEvents();
}
