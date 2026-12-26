// App shell island (ADR 0025): navigation progress, focus and announcement after boosted page swaps, file pickers,
// copy buttons, confirm dialogs for forms with data-confirm and closable toasts. Texts come from the page (message
// catalog), never from this file.
import './push';
import './setup';
import { registerWorker } from './worker';

const html = document.documentElement;
let lastMain: Element | null = null;

// htmx wraps swaps in view transitions; when the browser skips one (another transition is running, e.g. the
// cross-document one of a page load) its promises reject with an AbortError or, while the new page is still being
// revealed, an InvalidStateError nobody handles. The swap itself still happens, so a skipped transition is not an
// error.
const skippedTransition = new Set(['AbortError', 'InvalidStateError']);
const startViewTransition = document.startViewTransition?.bind(document);
if (startViewTransition) {
  document.startViewTransition = ((arg?: ViewTransitionUpdateCallback) => {
    const vt = startViewTransition(arg);
    const skipped = (err: unknown) => {
      if (!(err instanceof DOMException && skippedTransition.has(err.name))) throw err;
    };
    vt.ready.catch(skipped);
    vt.finished.catch(skipped);
    vt.updateCallbackDone.catch(skipped);
    return vt;
  }) as typeof document.startViewTransition;
}

// --- navigation progress, focus and announcement ---

function isPageSwap(e: Event): boolean {
  const ctx = (e as CustomEvent<{ ctx?: { target?: Element } }>).detail?.ctx;
  return ctx?.target === document.body;
}

document.addEventListener('htmx:before:request', (e) => {
  if (isPageSwap(e)) html.classList.add('is-navigating');
});
document.addEventListener('htmx:finally:request', () => html.classList.remove('is-navigating'));

// hashField is the form field the URL points at (the profile gaps link to /profile#f-email) or the page names
// (data-focus-field, e.g. a station just added), if any.
function hashField(): HTMLElement | null {
  const named = document.querySelector<HTMLElement>('#main [data-focus-field]')?.dataset.focusField;
  const id = decodeURIComponent(location.hash.slice(1)) || named || '';
  const el = id ? document.getElementById(id) : null;
  return el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement || el instanceof HTMLSelectElement ? el : null;
}

// focusHashField moves to the field of the URL: browsers only scroll to it, a keyboard user wants to type there.
function focusHashField(): boolean {
  const field = hashField();
  if (!field) return false;
  field.focus({ preventScroll: true });
  // A frame later: a boosted page change scrolls to the top after settling.
  requestAnimationFrame(() => field.scrollIntoView({ block: 'center' }));
  return true;
}

addEventListener('hashchange', focusHashField);
focusHashField(); // a full page load (no settle event)

function afterPage(): void {
  const main = document.getElementById('main');
  if (!main || main === lastMain) return;
  const first = lastMain === null;
  lastMain = main;
  if (first) {
    focusHashField(); // otherwise the initial load keeps the browser's own focus handling
    return;
  }
  const heading = main.querySelector<HTMLElement>('h1');
  if (heading && !heading.hasAttribute('tabindex')) heading.tabIndex = -1;
  if (!focusHashField()) {
    (heading ?? main).focus({ preventScroll: true });
    window.scrollTo({ top: 0 });
  }
  const announcer = document.getElementById('route-announcer');
  if (announcer) {
    announcer.textContent = '';
    window.setTimeout(() => {
      announcer.textContent = heading?.textContent?.trim() || document.title;
    }, 50);
  }
}

document.addEventListener('htmx:after:settle', afterPage);

// --- parts that open for editing ---
// A form that just came in place of a statement takes the focus with its first control; after saving, the focus goes
// back to the statement, so the keyboard stays where the user was.

let editing = '';

document.addEventListener('htmx:before:swap', () => {
  editing = document.activeElement?.closest<HTMLElement>('li[id], section[id]')?.id ?? '';
});

document.addEventListener('htmx:after:settle', () => {
  if (!editing) return;
  const part = document.getElementById(editing);
  editing = '';
  if (!part || part.contains(document.activeElement)) return;
  const form = part.querySelector<HTMLElement>('form');
  const to =
    form?.querySelector<HTMLElement>('input:not([type="hidden"]):not([hidden]), select, textarea:not([hidden])') ??
    part.querySelector<HTMLElement>('a, button');
  to?.focus({ preventScroll: !form });
});

// --- back to where one was ---
// Back and forward fetch the page anew, so the browser cannot put it back to where the reader was: this does.
const read = new Map<string, number>();
let backTo: number | undefined;
document.addEventListener('scroll', () => read.set(location.href, scrollY), { passive: true });
window.addEventListener('popstate', () => {
  backTo = read.get(location.href);
});
document.addEventListener('htmx:after:settle', () => {
  if (backTo === undefined) return;
  scrollTo({ top: backTo, behavior: 'instant' });
  backTo = undefined;
});

// --- file pickers ---
// File pickers (ui.FileInput) show the chosen file's name next to their button; the empty text comes back on reset.
// A form with nothing to decide after the choice (data-autosubmit) goes on by itself, also after one from a list.
document.addEventListener('change', (e) => {
  const input = e.target as HTMLInputElement;
  if (e.target instanceof HTMLSelectElement && e.target.form?.hasAttribute('data-autosubmit')) e.target.form.requestSubmit();
  if (input.type !== 'file') return;
  const out = input.parentElement?.querySelector<HTMLElement>('[data-file-name]');
  if (out) {
    out.dataset.empty ??= out.textContent ?? '';
    out.textContent = input.files?.[0]?.name ?? out.dataset.empty;
  }
  const form = input.form;
  if (input.files?.length && form?.hasAttribute('data-autosubmit')) {
    form.dataset.sending = '';
    form.requestSubmit();
  }
});

// --- copy buttons ---
// A button with data-copy="<field id>" copies that field's value; the screen reader hears data-copied. Without the
// clipboard (an insecure context) the field is selected, so Ctrl+C copies it.

document.addEventListener('click', (e) => {
  const btn = (e.target as Element).closest?.<HTMLElement>('[data-copy]');
  const field = btn && document.getElementById(btn.dataset.copy || '');
  if (!(field instanceof HTMLInputElement || field instanceof HTMLTextAreaElement)) return;
  const done = () => {
    const announcer = document.getElementById('route-announcer');
    const label = btn.querySelector('span');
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

// --- confirm dialogs ---

let confirmed: HTMLFormElement | null = null;

document.addEventListener(
  'submit',
  (e) => {
    const form = e.target as HTMLFormElement;
    // The button that submits may carry its own question (a delete next to save).
    let text = ((e as SubmitEvent).submitter as HTMLElement | null)?.dataset.confirm || form.dataset.confirm;
    if (!text && !form.hasAttribute('data-dirty') && dirty()) {
      text = document.querySelector<HTMLElement>('[data-t-unsaved]')?.dataset.tUnsaved ?? '';
    }
    if (!text || confirmed === form) {
      confirmed = null;
      return;
    }
    const dialog = document.getElementById('confirm-dialog') as HTMLDialogElement | null;
    const body = document.getElementById('confirm-text');
    const ok = dialog?.querySelector<HTMLButtonElement>('[data-confirm-ok]');
    if (!dialog || !body || !ok) return; // no dialog: the native submit goes ahead
    e.preventDefault();
    e.stopImmediatePropagation();
    const submitter = (e as SubmitEvent).submitter;
    body.textContent = text;
    ok.onclick = () => {
      dialog.close();
      for (const f of document.querySelectorAll<HTMLFormElement>('form[data-dirty]')) delete f.dataset.dirty;
      confirmed = form;
      form.requestSubmit(submitter instanceof HTMLButtonElement ? submitter : undefined);
    };
    dialog.showModal();
  },
  true,
);

// --- unsaved changes ---
// Forms with data-dirty-guard remember edits; leaving the page by a link or closing it asks first. The question
// comes from the page (data-t-unsaved).

function dirty(): boolean {
  return !!document.querySelector('form[data-dirty-guard][data-dirty]');
}

document.addEventListener('input', (e) => {
  const form = (e.target as Element).closest?.<HTMLFormElement>('form[data-dirty-guard]');
  if (form) form.dataset.dirty = '1';
});

document.addEventListener('submit', (e) => {
  delete (e.target as HTMLFormElement).dataset.dirty;
});

window.addEventListener('beforeunload', (e) => {
  if (dirty()) e.preventDefault();
});

// Leaving the page cuts running requests (the bell, live parts). Abort them first, so htmx treats them as
// cancelled instead of reporting "Failed to fetch" as an error.
interface RequestCtx {
  request?: { abort?: () => void };
}
const running = new Set<RequestCtx>();
// A live event between beforeunload and the new page would start a request that nothing aborts: once the page is
// being left (and no unsaved form holds it), no new request starts. A page restored from the cache runs again.
let leaving = false;
window.addEventListener('beforeunload', () => {
  if (!dirty()) leaving = true;
});
window.addEventListener('pageshow', () => {
  leaving = false;
});
document.addEventListener('htmx:before:request', (e) => {
  if (leaving) {
    e.preventDefault();
    return;
  }
  const ctx = (e as CustomEvent<{ ctx?: RequestCtx }>).detail?.ctx;
  if (ctx) running.add(ctx);
});
document.addEventListener('htmx:finally:request', (e) => {
  const ctx = (e as CustomEvent<{ ctx?: RequestCtx }>).detail?.ctx;
  if (ctx) running.delete(ctx);
});
// Chrome cancels the old document's fetches as soon as a navigation starts, before pagehide: abort there too.
const abortRunning = (): void => {
  for (const ctx of running) ctx.request?.abort?.();
  running.clear();
};
window.addEventListener('beforeunload', abortRunning);
window.addEventListener('pagehide', abortRunning);

document.addEventListener(
  'click',
  (e) => {
    const link = (e.target as Element).closest?.<HTMLAnchorElement>('a[href]');
    if (!link || !dirty() || link.getAttribute('href')?.startsWith('#')) return;
    const dialog = document.getElementById('confirm-dialog') as HTMLDialogElement | null;
    const body = document.getElementById('confirm-text');
    const ok = dialog?.querySelector<HTMLButtonElement>('[data-confirm-ok]');
    if (!dialog || !body || !ok) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    body.textContent = document.querySelector<HTMLElement>('[data-t-unsaved]')?.dataset.tUnsaved ?? '';
    ok.onclick = () => {
      dialog.close();
      for (const f of document.querySelectorAll<HTMLFormElement>('form[data-dirty]')) delete f.dataset.dirty;
      link.click(); // not dirty any more: the click goes its normal way
    };
    dialog.showModal();
  },
  true,
);

// --- live parts ---
// A part that refreshes itself ([data-live]) waits while the user works in it: a typed answer, an open detail or a
// browser they control must not be swapped away. The next event refreshes it.

document.addEventListener('htmx:before:request', (e) => {
  const el = (e as CustomEvent<{ ctx?: { sourceElement?: Element } }>).detail?.ctx?.sourceElement;
  if (!el?.matches('[data-live]')) return;
  const at = document.activeElement;
  const steering = at instanceof HTMLCanvasElement && at.closest<HTMLElement>('[data-live-view]')?.dataset.mode === 'interactive';
  const busy = el.contains(at) && (steering || at?.matches('input, textarea, select'));
  if (busy || el.querySelector('form[data-dirty], details[open]')) e.preventDefault();
});

document.addEventListener('input', (e) => {
  const form = (e.target as Element).closest?.<HTMLFormElement>('[data-live] form');
  if (form) form.dataset.dirty = '1';
});

// --- pages of another frame, and requests that fail ---

interface Answer extends RequestCtx {
  text?: string;
  sourceElement?: Element;
  response?: { status: number; headers: Headers; raw: { url: string } };
}
const answerOf = (e: Event): Answer | undefined => (e as CustomEvent<{ ctx?: Answer }>).detail?.ctx;

// The pages for visitors have their own style sheet: such an answer (signed out, the session is over) is loaded, not
// swapped in.
document.addEventListener('htmx:after:request', (e) => {
  const ctx = answerOf(e);
  if (!ctx?.response || !/^<!doctype html><html[^>]* data-public/i.test(ctx.text ?? '')) return;
  e.preventDefault();
  leaving = true;
  location.assign(ctx.response.raw.url);
});

// say shows a message of the page (template[data-toast]) once.
function say(kind: string): void {
  const region = document.getElementById('toasts');
  const el = document.querySelector<HTMLTemplateElement>(`template[data-toast="${kind}"]`)?.content.firstElementChild?.cloneNode(true);
  if (!region || !(el instanceof HTMLElement)) return;
  hush(kind);
  el.dataset.kind = kind;
  region.append(el);
}

function hush(kind: string): void {
  document.querySelector(`#toasts [data-kind="${kind}"]`)?.remove();
}

// Parts that refresh by themselves fail quietly, they try again.
const byItself = (ctx?: Answer): boolean => !!ctx?.sourceElement?.matches('[data-live], #run');

document.addEventListener('htmx:error', (e) => {
  const ctx = answerOf(e);
  if (!ctx?.request || ctx.response || leaving || byItself(ctx)) return;
  say('offline');
});
document.addEventListener('htmx:response:error', (e) => {
  const ctx = answerOf(e);
  if (ctx?.response?.headers.get('HX-Reswap') === 'none' && !byItself(ctx)) say('failed');
});
document.addEventListener('htmx:after:swap', () => hush('offline'));
window.addEventListener('offline', () => say('offline'));
window.addEventListener('online', () => hush('offline'));

// The service worker answers with a page of its own when there is no connection.
if ('serviceWorker' in navigator) {
  window.addEventListener('load', () => void registerWorker().catch(() => undefined));
}

// --- toasts ---

document.addEventListener('click', (e) => {
  (e.target as Element).closest('[data-dismiss]')?.closest('.ui-toast')?.remove();
});

lastMain = document.getElementById('main');

// A field for points starts each line with one: at the first letter and after Enter; Enter on an empty point ends it.
document.addEventListener('keydown', (e) => {
  const f = e.target;
  if (!(f instanceof HTMLTextAreaElement) || !f.matches('[data-points]') || e.isComposing || e.ctrlKey || e.metaKey || e.altKey) return;
  const start = f.value.lastIndexOf('\n', f.selectionStart - 1) + 1;
  if (e.key === 'Enter' && !e.shiftKey) {
    e.preventDefault();
    if (f.value.slice(start, f.selectionStart).trim() === '•') f.setRangeText('', start, f.selectionStart, 'end');
    else f.setRangeText('\n• ', f.selectionStart, f.selectionEnd, 'end');
    f.dispatchEvent(new Event('input', { bubbles: true }));
  } else if (e.key.length === 1 && f.value === '') {
    f.setRangeText('• ', 0, 0, 'end');
  }
});
