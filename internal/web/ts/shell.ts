// App shell island (ADR 0025): navigation progress, focus and announcement after boosted page swaps, live
// navigation counters, file pickers, confirm dialogs for forms with data-confirm and closable toasts. Texts come from
// the page (message catalog), never from this file.

type Counts = Record<string, number>;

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

// --- dialogs ---

// A dialog opens on its first field, not on the close button that comes first in the markup: typing goes where the
// user expects, and Enter no longer closes the dialog. Dialogs without fields (menus, drawers) keep the browser's focus.
document.addEventListener(
  'toggle',
  (e) => {
    const dialog = e.target;
    if (!(dialog instanceof HTMLDialogElement) || !dialog.open || dialog.querySelector('[autofocus]')) return;
    const field = dialog.querySelector<HTMLElement>(
      '.ui-dialog-body :is(input:not([type="hidden"]), textarea, select):not(:disabled)',
    );
    field?.focus();
  },
  true,
);

// --- counters ---

let countTimer = 0;

async function refreshCounts(): Promise<void> {
  const res = await fetch('/shell/counts', { headers: { Accept: 'application/json' } });
  if (!res.ok) return;
  const counts = (await res.json()) as Counts;
  for (const el of document.querySelectorAll<HTMLElement>('[data-count]')) {
    const n = counts[el.dataset.count ?? ''] ?? 0;
    el.textContent = String(n);
    el.hidden = n === 0;
  }
}

document.body.addEventListener('getafjob:app', () => {
  window.clearTimeout(countTimer);
  // A refresh cut off by leaving the page is fine: the next event brings the counts again.
  countTimer = window.setTimeout(() => refreshCounts().catch(() => undefined), 400);
});

// File pickers (ui.FileInput) show the chosen file's name next to their button; the empty text comes back on reset.
document.addEventListener('change', (e) => {
  const input = e.target as HTMLInputElement;
  if (!input.classList?.contains('ui-file-input')) return;
  const out = input.parentElement?.querySelector<HTMLElement>('[data-file-name]');
  if (!out) return;
  out.dataset.empty ??= out.textContent ?? '';
  out.textContent = input.files?.[0]?.name ?? out.dataset.empty;
  // A form with nothing to decide after the choice (the CV of the setup) goes on by itself.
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
  if (!(field instanceof HTMLInputElement)) return;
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
  const busy = el.contains(document.activeElement) && document.activeElement?.matches('input, textarea, select, canvas');
  if (busy || el.querySelector('form[data-dirty], details[open]')) e.preventDefault();
});

document.addEventListener('input', (e) => {
  const form = (e.target as Element).closest?.<HTMLFormElement>('[data-live] form');
  if (form) form.dataset.dirty = '1';
});

// The open row of the job list follows the panel: a click marks it at once, before the panel arrives. Without room
// for the panel the link simply opens the page of the job; htmx, bound to the link, does not see the click then.
const roomForPanel = matchMedia('(min-width: 68.76rem)');

document.addEventListener('click', (e) => {
  const link = (e.target as Element).closest?.('[data-panel-link]');
  if (!link) return;
  if (!roomForPanel.matches) {
    e.stopImmediatePropagation();
    return;
  }
  for (const a of document.querySelectorAll('[data-panel-link][aria-current]')) a.removeAttribute('aria-current');
  link.setAttribute('aria-current', 'true');
}, true);

// --- toasts ---

document.addEventListener('click', (e) => {
  (e.target as Element).closest('[data-dismiss]')?.closest('.ui-toast')?.remove();
});

lastMain = document.getElementById('main');
