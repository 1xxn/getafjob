// Help: the panel that opens beside the page, the search while somebody types, and the conversation with support, live.
// The same addresses work as pages without this file. Asked for with the header X-Help the server sends only the inner
// part; the browser parses it as a document in which nothing runs, so no HTML is built from strings here.

type Part = 'panel' | 'results';

interface Answer {
  status: number;
  url: string;
  doc: Document | null;
}

function ask(method: string, url: string, part: Part, body?: FormData): Promise<Answer> {
  return new Promise((resolve, reject) => {
    const x = new XMLHttpRequest();
    x.open(method, url);
    x.responseType = 'document';
    x.setRequestHeader('X-Help', part);
    x.setRequestHeader('X-Help-Page', location.pathname);
    x.onload = () => resolve({ status: x.status, url: x.responseURL || url, doc: x.responseXML });
    x.onerror = () => reject(new Error('network'));
    x.send(body);
  });
}

// fill puts the parts of an answer into an element.
function fill(el: Element, a: Answer): void {
  el.replaceChildren(...Array.from(a.doc?.body.childNodes ?? [], (n) => document.importNode(n, true)));
}

const ok = (a: Answer): boolean => (a.status < 400 || a.status === 422) && !!a.doc?.body.firstElementChild;

// --- the panel ---

const kept = 'help'; // the view that was open, for the next page of this tab
const home = '/help';
const panel = (): HTMLDialogElement | null => document.querySelector<HTMLDialogElement>('dialog#help');
const view = (): HTMLElement | null => document.querySelector<HTMLElement>('[data-help-view]');
const phone = matchMedia('(max-width: 51.99rem)');
let opener: HTMLElement | null = null;
let turn = 0; // the last request wins

async function show(url: string, focus = true, body?: FormData): Promise<void> {
  const el = view();
  if (!el) return;
  const mine = ++turn;
  el.setAttribute('aria-busy', 'true');
  let a: Answer | null = null;
  try {
    a = await ask(body ? 'POST' : 'GET', url, 'panel', body);
  } catch {
    a = null;
  }
  if (mine !== turn) return;
  el.removeAttribute('aria-busy');
  if (!a || !ok(a) || !new URL(a.url).pathname.startsWith(home)) {
    if (a && !new URL(a.url).pathname.startsWith(home)) return location.assign(a.url); // signed out meanwhile
    const p = document.createElement('p');
    p.className = 'help-none';
    p.setAttribute('role', 'alert');
    p.textContent = el.dataset.failed ?? '';
    if (body) el.prepend(p); // what was written stays
    else el.replaceChildren(p);
    return;
  }
  fill(el, a);
  const at = new URL(a.url);
  if (a.status !== 422) sessionStorage.setItem(kept, at.pathname + at.search);
  const title = document.getElementById('help-title');
  if (title) title.textContent = el.querySelector<HTMLElement>('[data-help-name]')?.dataset.helpName ?? '';
  document.querySelector('[data-help-back]')?.toggleAttribute('hidden', at.pathname === home);
  chat();
  el.scrollTop = 0;
  if (!focus) return;
  const field = el.querySelector<HTMLElement>('[role="alert"], .help-form textarea, .chat-form textarea');
  (phone.matches && !body ? title : (field ?? title))?.focus();
}

function open(url: string, focus = true): void {
  const d = panel();
  if (!d) return;
  if (!d.open) {
    if (phone.matches) d.showModal();
    else d.show();
  }
  document.documentElement.classList.add('help-on');
  void show(url, focus);
}

function close(): void {
  sessionStorage.removeItem(kept);
  turn++;
  panel()?.close();
  document.documentElement.classList.remove('help-on');
  leave();
  view()?.replaceChildren();
  opener?.focus();
}

document.addEventListener(
  'click',
  (e) => {
    const t = e.target as Element;
    if (e.defaultPrevented || e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
    if (t.closest?.('[data-help-close]')) return close();
    if (t.closest?.('[data-help-back]')) return void show(home);
    const link = t.closest?.<HTMLAnchorElement>('a[href]');
    if (!link || !panel()) return;
    if (link.hasAttribute('data-help')) {
      e.preventDefault();
      e.stopImmediatePropagation();
      if (panel()?.open && link.classList.contains('help-open')) return close();
      opener = link;
      const url = link.getAttribute('href') ?? home;
      return open(url === home ? (unread() ? '/help/messages' : home) : url);
    }
    if (!link.closest('dialog#help')) return;
    const to = new URL(link.href);
    if (link.target || to.origin !== location.origin) return;
    if (to.pathname === home || to.pathname.startsWith(home + '/')) {
      e.preventDefault();
      e.stopImmediatePropagation();
      void show(to.pathname + to.search);
    } else if (phone.matches) {
      close(); // the panel covers the page they want to see
    }
  },
  true,
);

document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape' && panel()?.open && panel()?.contains(document.activeElement)) {
    e.preventDefault();
    close();
  }
});

document.addEventListener('close', (e) => {
  if (e.target === panel() && document.documentElement.classList.contains('help-on')) close();
}, true);

document.addEventListener(
  'submit',
  (e) => {
    const form = e.target as HTMLFormElement;
    const by = (e as SubmitEvent).submitter as HTMLButtonElement | null;
    const inChat = form.matches('[data-chat-form], [data-chat-act]');
    if (!inChat && !form.closest('dialog#help')) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    if (inChat) return void send(form, by);
    if (form.method === 'get') return; // the search is live already
    const data = new FormData(form, by);
    if (by) by.disabled = true;
    void show(form.getAttribute('action') ?? home, true, data).finally(() => by && (by.disabled = false));
  },
  true,
);

// --- the search ---

let typing = 0;
document.addEventListener('input', (e) => {
  const field = e.target as HTMLInputElement;
  if (!field.matches?.('[data-help-search]')) return;
  window.clearTimeout(typing);
  typing = window.setTimeout(async () => {
    const out = field.closest('.help-home, .help-public')?.querySelector('[data-help-results]');
    const q = field.value.trim();
    try {
      const a = await ask('GET', home + (q ? '?q=' + encodeURIComponent(q) : ''), 'results');
      if (out && ok(a) && field.value.trim() === q) fill(out, a);
    } catch {
      // the answers that are there stay
    }
  }, 180);
});

// --- the conversation ---

const room = (): HTMLElement | null => document.querySelector<HTMLElement>('dialog#help[open] [data-chat]') ?? document.querySelector<HTMLElement>('main [data-chat]');
let stream: EventSource | null = null;
let hush = 0;
let told = 0;

const atEnd = (log: Element): boolean => log.scrollHeight - log.scrollTop - log.clientHeight < 60;
const toEnd = (log: Element): void => {
  log.scrollTop = log.scrollHeight;
};

// chat starts the conversation that is on the page, if any.
function chat(): void {
  const el = room();
  if (!el) return leave();
  const log = el.querySelector('[data-chat-log]');
  if (log) {
    toEnd(log);
    for (const img of log.querySelectorAll('img')) img.addEventListener('load', () => toEnd(log), { once: true });
  }
  seen();
  const own = el.dataset.chatEvents;
  if (own && !stream) {
    // A visitor has a stream for this one conversation; the pages of a user have theirs already (events.ts).
    stream = new EventSource(own);
    stream.addEventListener('support', (e: MessageEvent) => heard(JSON.parse(e.data as string) as Heard));
    stream.addEventListener('open', () => void refresh());
  }
}

function leave(): void {
  stream?.close();
  stream = null;
}

const post = (url: string): Promise<unknown> => fetch(url, { method: 'POST', headers: { 'X-Help': 'panel' } }).catch(() => undefined);

// seen tells the other side that somebody is really looking.
function seen(): void {
  const el = room();
  if (el && document.visibilityState === 'visible') void post(el.dataset.chat + '/read').then(() => count(false));
}

let running: Promise<void> | null = null;
let again = false;

// refresh brings the conversation up to date without touching what is being written.
function refresh(): Promise<void> {
  if (running) {
    again = true;
    return running;
  }
  running = (async () => {
    do {
      again = false;
      const el = room();
      if (!el) return;
      const a = await ask('GET', el.dataset.chat ?? '', 'panel').catch(() => null);
      const next = a && ok(a) ? a.doc?.querySelector('[data-chat]') : null;
      if (next && el.isConnected) merge(el, next);
    } while (again);
  })().finally(() => {
    running = null;
  });
  return running;
}

// merge keeps every message that did not change, so that a screen reader reads only what is new.
function merge(el: HTMLElement, next: Element): void {
  const log = el.querySelector('[data-chat-log]');
  const fresh = next.querySelector('[data-chat-log]');
  if (log && fresh) {
    const stay = atEnd(log);
    const have = new Map(Array.from(log.children, (li) => [(li as HTMLElement).dataset.id, li]));
    const before = log.children.length;
    for (const li of Array.from(fresh.children)) {
      const old = have.get((li as HTMLElement).dataset.id);
      if (!old) log.append(document.importNode(li, true));
      else if (!old.isEqualNode(li)) old.replaceWith(document.importNode(li, true));
    }
    if (stay || log.children.length === before) toEnd(log);
    if (log.children.length > before) el.querySelector('[data-chat-typing]')?.setAttribute('hidden', '');
  }
  for (const part of ['top', 'end']) {
    const old = el.querySelector(`[data-chat-part="${part}"]`);
    const now = next.querySelector(`[data-chat-part="${part}"]`);
    if (old && now && !old.isEqualNode(now)) old.replaceWith(document.importNode(now, true));
  }
  const solve = el.querySelector('.chat-solve');
  const nowSolve = next.querySelector('.chat-solve');
  if (solve && !nowSolve) solve.remove();
  if (!solve && nowSolve) el.append(document.importNode(nowSolve, true));
}

async function send(form: HTMLFormElement, by: HTMLButtonElement | null): Promise<void> {
  const el = form.closest<HTMLElement>('[data-chat]');
  if (!el || form.dataset.sending) return;
  const text = form.querySelector('textarea');
  const files = form.querySelector<HTMLInputElement>('input[type="file"]');
  if (text && !text.value.trim() && !files?.files?.length) return text.focus();
  const data = new FormData(form, by);
  form.dataset.sending = '1';
  let a: Answer | null = null;
  try {
    a = await ask('POST', form.getAttribute('action') ?? '', 'panel', data);
  } catch {
    a = null;
  }
  delete form.dataset.sending;
  if (form.hasAttribute('data-chat-act')) return void refresh();
  form.querySelector('.chat-problem')?.remove();
  const problem = a?.doc?.querySelector('.chat-problem');
  if (!a || !ok(a) || problem) {
    const p = document.createElement('p');
    p.className = 'chat-problem';
    p.setAttribute('role', 'alert');
    p.textContent = problem?.textContent ?? view()?.dataset.failed ?? '';
    form.prepend(p);
    return;
  }
  form.reset();
  names(files);
  const next = a.doc?.querySelector('[data-chat]');
  if (next) merge(el, next);
  const log = el.querySelector('[data-chat-log]');
  if (log) toEnd(log);
  text?.focus();
}

// Enter sends where there is a keyboard, Shift and Enter begin a new line; on a phone Enter is a new line.
document.addEventListener('keydown', (e) => {
  const text = e.target as HTMLElement;
  if (e.key !== 'Enter' || e.shiftKey || e.isComposing || !text.matches?.('.chat-form textarea')) return;
  if (!matchMedia('(pointer: fine)').matches) return;
  e.preventDefault();
  text.closest('form')?.requestSubmit();
});

document.addEventListener('input', (e) => {
  if (!(e.target as Element).matches?.('.chat-form textarea') || Date.now() - told < 3000) return;
  told = Date.now();
  const el = room();
  if (el) void post(el.dataset.chat + '/typing');
});

function names(input: HTMLInputElement | null): void {
  const out = input?.closest('.chat-files')?.querySelector<HTMLElement>('[data-chat-names]');
  if (!input || !out) return;
  out.dataset.empty ??= out.textContent ?? '';
  out.textContent = Array.from(input.files ?? [], (f) => f.name).join(', ') || out.dataset.empty;
}

document.addEventListener('change', (e) => {
  const input = e.target as HTMLInputElement;
  if (input.matches?.('[data-chat-files]')) names(input);
});

interface Heard {
  app: string;
  event: string;
  from: string;
}

// heard is what the other side did.
function heard(ev: Heard): void {
  const el = room();
  const here = !!el && (el.dataset.chat?.includes(ev.app) || !!el.dataset.chatEvents);
  if (ev.event === 'typing') {
    const other = el?.dataset.chatSide === 'desk' ? 'customer' : 'desk'; // in the console the customer is the other side
    const note = here && ev.from === other ? el?.querySelector('[data-chat-typing]') : null;
    note?.removeAttribute('hidden');
    window.clearTimeout(hush);
    hush = window.setTimeout(() => document.querySelector('[data-chat-typing]')?.setAttribute('hidden', ''), 6000);
    return;
  }
  if (here || ev.event === 'here') void refresh().then(() => ev.event === 'message' && here && seen());
  if (ev.event === 'message' && ev.from === 'desk' && !here) count(true);
}

document.addEventListener('getafjob:support', (e) => heard((e as CustomEvent<Heard>).detail));

// count shows on every page that an answer waits.
const unread = (): boolean => !document.querySelector('[data-help-new]')?.hasAttribute('hidden');
function count(on: boolean): void {
  document.querySelector('[data-help-new]')?.toggleAttribute('hidden', !on);
}

document.addEventListener('visibilitychange', () => {
  if (document.visibilityState === 'visible' && room()) void refresh().then(seen);
});

// --- every page ---

let main: Element | null = null;

// A boosted link brings a new body: the panel opens again where it was, without taking the focus.
function begin(): void {
  const now = document.getElementById('main');
  if (now === main) return;
  main = now;
  document.documentElement.classList.remove('help-on');
  leave();
  const url = sessionStorage.getItem(kept);
  if (url && panel() && !phone.matches && !location.pathname.startsWith(home)) open(url, false);
  else chat();
}

document.addEventListener('htmx:after:settle', begin);
begin();
