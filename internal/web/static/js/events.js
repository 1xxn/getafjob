// ts/events.ts
function initEvents() {
  if (!("EventSource" in window) || !document.body.dataset.events) return;
  const source = new EventSource("/events");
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
  window.addEventListener("pagehide", () => source.close());
}
if (document.readyState === "loading") {
  document.addEventListener("DOMContentLoaded", initEvents);
} else {
  initEvents();
}
