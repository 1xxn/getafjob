// Live changes (#166, #245): one EventSource per page. Application changes and mails are re-dispatched
// as "getafjob:app" on the body, the crawl and new ratings as "getafjob:jobs", so htmx elements refresh with
// hx-trigger="getafjob:app from:body" or "getafjob:jobs from:body". Conversations with support are "getafjob:support"
// (help.ts).

interface AppEvent {
  id: number;
  app: string;
  event: string;
  from: string;
  to: string;
}

// The browser connects again on its own after a lost connection, but gives up after an error page (an update of the
// server, a signed-out session): then it is tried again after this time, longer with each try.
const retryFirst = 5_000;
const retryLast = 60_000;

let wait = retryFirst;
let before = false; // whether this page was connected already

function initEvents(): void {
  if (!('EventSource' in window) || !document.body.dataset.events) return;
  const source = new EventSource('/events');
  let left = false;
  source.addEventListener('open', () => {
    wait = retryFirst;
  });
  source.addEventListener('error', () => {
    if (left || source.readyState !== EventSource.CLOSED) return;
    left = true;
    setTimeout(initEvents, wait);
    wait = Math.min(wait * 2, retryLast);
  });
  source.addEventListener('app', (e: MessageEvent) => {
    let ev: AppEvent;
    try {
      ev = JSON.parse(e.data as string) as AppEvent;
    } catch {
      return;
    }
    document.body.dispatchEvent(new CustomEvent('getafjob:app', { detail: ev }));
  });
  source.addEventListener('jobs', (e: MessageEvent) => {
    let detail: unknown = null;
    try {
      detail = JSON.parse(e.data as string);
    } catch {
      return;
    }
    document.body.dispatchEvent(new CustomEvent('getafjob:jobs', { detail }));
  });
  source.addEventListener('support', (e: MessageEvent) => {
    let detail: unknown = null;
    try {
      detail = JSON.parse(e.data as string);
    } catch {
      return;
    }
    document.body.dispatchEvent(new CustomEvent('getafjob:support', { detail, bubbles: true }));
  });
  // After a restart of the server the replay is empty: an open conversation asks for what it missed.
  source.addEventListener('open', () => {
    if (before) document.body.dispatchEvent(new CustomEvent('getafjob:support', { detail: { app: '', event: 'here', from: '' }, bubbles: true }));
    before = true;
  });
  window.addEventListener('pagehide', () => {
    left = true;
    source.close();
  });
}

if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', initEvents);
} else {
  initEvents();
}
