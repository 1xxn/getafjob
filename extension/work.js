// Applications from this browser: the server decides every step, this file carries out one after the other in a tab in the
// background and tells what came of it. It only opens pages of the application systems in sites.js, and it only calls
// the functions of content/page.js: the server cannot send code.

import { FORMS } from './sites.js';

const { version } = chrome.runtime.getManifest();
const t = (key, ...args) => chrome.i18n.getMessage(key, args);

export function mayOpen(address) {
  let u;
  try { u = new URL(address); } catch { return false; }
  return FORMS.some((p) => {
    const [, scheme, host] = p.match(/^(\w+):\/\/([^/]+)\//);
    return u.protocol === `${scheme}:` && (host.startsWith('*.') ? u.hostname.endsWith(host.slice(1)) : u.host === host || u.hostname === host);
  });
}

const session = () => chrome.storage.session.get(null);
const keep = (values) => chrome.storage.session.set(values);

export async function call(serverUrl, token, method, body) {
  const res = await fetch(`${serverUrl}/runner.v1.${method}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'Connect-Protocol-Version': '1', ...(token && { Authorization: `Bearer ${token}` }) },
    body: JSON.stringify(body),
    credentials: 'omit',
    redirect: 'error',
    signal: AbortSignal.timeout(28000),
  });
  if (res.ok) return res.json();
  const err = new Error(`HTTP ${res.status}`);
  err.status = res.status;
  throw err;
}

// What the icon says.
async function icon() {
  const { token, paused } = await chrome.storage.local.get(['token', 'paused']);
  const { run, hold, about } = await session();
  let text = '';
  let title = t('appName');
  if (token && hold) [text, title] = ['!', t('waitsForYou', about?.company || '')];
  else if (token && run) [text, title] = ['\u2026', t('working', about?.company || '')];
  else if (token && paused) [text, title] = ['II', t('isPaused')];
  await chrome.action.setBadgeBackgroundColor({ color: hold ? '#8a5a00' : '#4a46c8' });
  await chrome.action.setBadgeTextColor({ color: '#ffffff' });
  await chrome.action.setBadgeText({ text });
  await chrome.action.setTitle({ title });
}

const NOTICE = 'hold';

async function release() {
  await keep({ hold: '' });
  await chrome.notifications.clear(NOTICE);
  await icon();
}

async function hold(kind) {
  await keep({ hold: kind });
  await icon();
  const { about } = await session();
  await chrome.notifications.create(NOTICE, {
    type: 'basic', iconUrl: chrome.runtime.getURL('icons/128.png'), silent: true,
    title: t('waitsForYou', about?.company || ''), message: t(kind === 'security_code' ? 'wantsCode' : 'wantsPerson'),
    buttons: [{ title: t('showPage') }],
  });
}

// Brings the page that waits to the front; only ever after a click of the user.
export async function show() {
  const { tab } = await session();
  if (!tab) return;
  const at = await chrome.tabs.update(tab, { active: true });
  await chrome.windows.update(at.windowId, { focused: true });
  await chrome.notifications.clear(NOTICE);
}

async function open(address) {
  if (!mayOpen(address)) throw new Error('address');
  const { tab } = await session();
  let at;
  if (tab) {
    at = await chrome.tabs.update(tab, { url: address }).catch(() => { throw new Error('closed'); });
  } else {
    const windows = await chrome.windows.getAll({ windowTypes: ['normal'] });
    const w = windows.find((x) => !x.incognito);
    if (!w) throw new Error('closed');
    at = await chrome.tabs.create({ windowId: w.id, url: address, active: false });
    await keep({ tab: at.id });
    await chrome.tabs.update(at.id, { autoDiscardable: false, muted: true });
  }
  await loaded(at.id);
}

async function loaded(tab) {
  await new Promise((done) => setTimeout(done, 300));
  for (const until = Date.now() + 25000; Date.now() < until;) {
    const at = await chrome.tabs.get(tab).catch(() => { throw new Error('closed'); });
    if (at.status === 'complete') return;
    await new Promise((done) => setTimeout(done, 200));
  }
}

// The tab of the run, while it shows a page the extension may read.
async function page() {
  const { tab } = await session();
  if (!tab) throw new Error('closed');
  const at = await chrome.tabs.get(tab).catch(() => { throw new Error('closed'); });
  if (!mayOpen(at.url || at.pendingUrl || '')) throw new Error('address');
  return at;
}

function limited(promise, ms) {
  let timer;
  return Promise.race([promise, new Promise((_, no) => { timer = setTimeout(() => no(new Error('no answer of the page')), ms); })])
    .finally(() => clearTimeout(timer));
}

async function inFrame(tab, frame, fn, arg = null) {
  const target = { tabId: tab, frameIds: [frame] };
  const has = await limited(chrome.scripting.executeScript({ target, injectImmediately: true, func: () => Boolean(globalThis.gajPage) }), 10000);
  if (!has[0]?.result) await limited(chrome.scripting.executeScript({ target, injectImmediately: true, files: ['content/page.js'] }), 10000);
  const res = await limited(chrome.scripting.executeScript({ target, injectImmediately: true, args: [fn, arg],
    func: (name, value) => (Object.hasOwn(gajPage, name) ? { value: gajPage[name](value) } : { unknown: true }) }), 15000);
  if (!res[0]?.result || res[0].result.unknown) throw new Error('the page changed');
  return res[0].result.value ?? null;
}

async function read() {
  const { id } = await page();
  const seen = await limited(chrome.scripting.executeScript({ target: { tabId: id, allFrames: true }, injectImmediately: true, func: () => true }), 10000);
  const out = [];
  for (const { frameId } of seen.toSorted((a, b) => a.frameId - b.frameId).slice(0, 20)) {
    try {
      out.push({ frame: frameId, data: await inFrame(id, frameId, 'extract', out.length) });
    } catch (err) {
      if (frameId === 0) throw err; // a frame may leave, the page may not
    }
  }
  return out;
}

const TYPES = { pdf: 'application/pdf', png: 'image/png', jpg: 'image/jpeg', jpeg: 'image/jpeg', txt: 'text/plain',
  docx: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document' };

async function upload(step, run) {
  const { serverUrl, token } = await chrome.storage.local.get(['serverUrl', 'token']);
  const { id } = await page();
  const files = [];
  for (const name of step.files) {
    const { content } = await call(serverUrl, token, 'ExtensionService/File', { run, name });
    files.push({ name, data: content, type: TYPES[name.split('.').pop().toLowerCase()] || 'application/octet-stream' });
  }
  const names = await inFrame(id, step.frame || 0, 'give', { id: step.arg, files });
  if (!names) throw new Error('not a file field');
  return names;
}

async function carryOut(step, run) {
  switch (step.do) {
    case 'open': return open(step.url);
    case 'reload': {
      const { id } = await page();
      await chrome.tabs.reload(id);
      return loaded(id);
    }
    case 'where': return (await page()).url;
    case 'read': return read();
    case 'run': {
      const { id } = await page();
      try {
        return await inFrame(id, step.frame || 0, step.fn, step.arg);
      } catch (err) {
        if (step.fn === 'press') return true; // the click led away from the page before it could answer
        throw err;
      }
    }
    case 'upload': return upload(step, run);
    case 'hold': return hold(step.arg);
    case 'go': return release();
    default: throw new Error('unknown step');
  }
}

const seconds = (d) => (d ? parseFloat(d) : 60);

async function finish() {
  const { tab } = await session();
  if (tab) await chrome.tabs.remove(tab).catch(() => {});
  await chrome.notifications.clear(NOTICE);
  await chrome.storage.session.clear();
}

// Forgets the connection; the server has ended it already or is told so.
export async function forget() {
  await finish();
  await chrome.alarms.clear('work');
  await chrome.storage.local.remove(['serverUrl', 'token', 'paused', 'last']);
  await icon();
}

// One question to the server and, if it has one, one step. It returns whether to go on at once.
async function turn() {
  const { serverUrl, token, paused } = await chrome.storage.local.get(['serverUrl', 'token', 'paused']);
  if (!token) return false;
  const s = await session();
  if (!s.run) {
    const windows = await chrome.windows.getAll({ windowTypes: ['normal'] });
    if (!windows.some((w) => !w.incognito)) { // no window: the browser counts as closed
      await chrome.alarms.create('work', { delayInMinutes: 1 });
      return false;
    }
  } else {
    // Should the browser stop this worker in the middle, the alarm starts it again.
    await chrome.alarms.create('work', { delayInMinutes: 0.5, periodInMinutes: 0.5 });
  }
  if (s.doing) { // stopped in the middle of a step: whether it happened is not known, so it is never done twice
    Object.assign(s, { step: s.doing, result: '', error: 'interrupted' });
    await keep({ step: s.step, result: '', error: s.error, doing: 0 });
  }
  let r;
  try {
    r = await call(serverUrl, token, 'ExtensionService/Next', { run: s.run || '', step: s.step || 0, resultJson: s.result || '',
      error: s.error || '', paused: Boolean(paused), version });
  } catch (err) {
    if (err.status === 401) { // disconnected in the app
      await forget();
      return false;
    }
    if (s.run && (s.misses || 0) < 3) {
      await keep({ misses: (s.misses || 0) + 1 });
      await new Promise((done) => setTimeout(done, 2000));
      return true;
    }
    await chrome.alarms.create('work', { delayInMinutes: s.run ? 0.5 : 1 });
    return false;
  }
  if (r.last) await chrome.storage.local.set({ last: r.last });
  if (!r.run) {
    await finish();
    await icon();
    const again = seconds(r.againIn);
    if (again < 10) {
      await new Promise((done) => setTimeout(done, again * 1000));
      return true;
    }
    if (paused) await chrome.alarms.clear('work');
    else await chrome.alarms.create('work', { delayInMinutes: Math.max(0.5, again / 60) });
    return false;
  }
  await keep({ run: r.run, misses: 0, ...(r.last && { about: { company: r.last.company, title: r.last.title } }) });
  if (!s.run) await icon();
  if (!r.step) return true;
  await keep({ doing: r.step });
  let result = null;
  let error = '';
  try {
    result = await carryOut(JSON.parse(r.stepJson), r.run);
  } catch (err) {
    error = String(err.message || err).slice(0, 200) || 'failed';
  }
  await keep({ doing: 0, step: r.step, result: JSON.stringify(result ?? null), error });
  return true;
}

let busy = null;
let again = false;

// Works until there is nothing to do; one at a time, however many windows are open.
export function work() {
  again = true;
  busy ??= (async () => {
    try {
      while (again) {
        again = false;
        while (await turn());
      }
    } finally {
      busy = null;
    }
  })();
  return busy;
}

export async function pause(on) {
  await chrome.storage.local.set({ paused: on });
  await icon();
  work();
}

chrome.alarms.onAlarm.addListener((a) => { if (a.name === 'work') work(); });
chrome.runtime.onStartup.addListener(() => work());
chrome.runtime.onInstalled.addListener(() => work());
chrome.notifications.onClicked.addListener(show);
chrome.notifications.onButtonClicked.addListener(show);

// A tab the page of a run opens by itself is not needed: the server opens the address of a link in the page's own tab.
// While the user has the page, what they open is theirs.
chrome.tabs.onCreated.addListener(async (tab) => {
  const { tab: mine, hold: theirs } = await session();
  if (mine && tab.openerTabId === mine && !theirs) await chrome.tabs.remove(tab.id).catch(() => {});
});
