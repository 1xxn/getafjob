import { SITE, siteOrigin, wanted } from '../sites.js';

const t = (key, ...args) => chrome.i18n.getMessage(key, args);
const el = (id) => document.getElementById(id);
const ask = (msg) => chrome.runtime.sendMessage(msg);

document.documentElement.lang = chrome.i18n.getUILanguage();
for (const e of document.querySelectorAll('[data-t]')) e.textContent = t(e.dataset.t);

const OUTCOMES = { submitted: 'lastSent', confirmed: 'lastSent', submit_unknown: 'lastUnknown', needs_input: 'lastWaits' };

// What happens with the user's applications.
function showNow(auth, now) {
  let key = 'nothingToDo';
  if (now.hold) key = 'waitsForYou';
  else if (now.run) key = 'working';
  else if (auth.paused) key = 'isPaused';
  el('now-state').textContent = t(key, now.about?.company || '');
  el('now').className = now.hold ? 'needs' : '';
  el('show-btn').hidden = !now.hold;
  el('add-job-btn').className = now.hold ? '' : 'primary';
  const { last } = auth;
  el('now-last').hidden = !last || Boolean(now.run);
  if (last) el('now-last').textContent = t(OUTCOMES[last.state] || 'lastStopped', last.title, last.company);
  el('pause-btn').textContent = t(auth.paused ? 'resume' : 'pause');
}

async function refresh() {
  const { auth, now } = await ask({ type: 'GET_STATUS' });
  const on = Boolean(auth.token);
  el('unpaired-view').hidden = on;
  el('paired-view').hidden = !on;
  if (on) {
    el('connected-as').textContent = t('connectedAs', new URL(auth.serverUrl).host);
    showNow(auth, now);
  } else {
    await offer();
  }
}

chrome.storage.onChanged.addListener(refresh);

function connectFailed(key) {
  el('connect-error').textContent = t(key);
  el('connect-error').hidden = false;
  el('pair-btn').disabled = el('connect-btn').disabled = false;
}

// Asks the browser for the sites, in one question, and connects. The question may close this popup: then the worker goes on.
async function connectWith(how) {
  el('connect-error').hidden = true;
  el('pair-btn').disabled = el('connect-btn').disabled = true;
  chrome.storage.session.set({ connecting: how });
  if (!(await chrome.permissions.request({ origins: wanted(how.serverUrl) }))) {
    chrome.storage.session.remove('connecting');
    connectFailed('notAllowed');
    return;
  }
  const res = await ask({ type: 'CONNECT', ...how });
  if (!res.success) connectFailed(res.error);
}

// On the page of getafjob that offers the extension one click is enough; the click on the icon lets it look for that.
async function offer() {
  let site = '';
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  try {
    const [res] = await chrome.scripting.executeScript({ target: { tabId: tab.id },
      func: () => (document.querySelector('form[data-getafjob-connect]') ? location.origin : '') });
    site = res?.result ? siteOrigin(res.result) : '';
  } catch { /* a page of the browser itself, or not a safe one */ }
  el('connect-btn').hidden = !site;
  el('connect-text').textContent = t(site ? 'connectHere' : 'connectText');
  el('with-code').hidden = Boolean(site);
  if (!site) return;
  el('connect-btn').textContent = t('connectWith', new URL(site).host);
  el('connect-btn').onclick = () => connectWith({ serverUrl: site, tab: tab.id });
}

el('server-url').value = SITE;
refresh();

el('pair-form').addEventListener('submit', (e) => {
  e.preventDefault();
  let serverUrl;
  try {
    serverUrl = siteOrigin(el('server-url').value.trim());
  } catch {
    connectFailed('badAddress');
    return;
  }
  connectWith({ serverUrl, code: el('pair-code').value.trim() });
});

el('show-btn').addEventListener('click', () => ask({ type: 'SHOW' }));
el('pause-btn').addEventListener('click', async () => {
  const { auth } = await ask({ type: 'GET_STATUS' });
  await ask({ type: 'PAUSE', on: !auth.paused });
});

// The page the user is on; the click gives access to it (activeTab), and only to it.
async function inPage(msg) {
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  await chrome.scripting.executeScript({ target: { tabId: tab.id }, files: ['content/content.js'] });
  return chrome.tabs.sendMessage(tab.id, msg);
}

// Sends the job open in the active tab (#686): the content script collects only its job markup.
const outcomes = { new: 'jobNew', known: 'jobKnown', hidden: 'jobHidden' };
const errors = { 'import.no_job': 'jobNone', 'import.invalid_url': 'jobInvalid', 'import.page_too_large': 'jobTooLarge', too_large: 'jobTooLarge' };

async function addJob() {
  let job;
  try {
    job = await inPage({ type: 'COLLECT_JOB' });
  } catch {
    return ['jobNone', false]; // a page of the browser itself
  }
  if (!job.success) return [errors[job.error] || 'jobFailed', false];
  const res = await ask({ type: 'IMPORT_JOB', url: job.url, page: job.page });
  if (res.success) return outcomes[res.data.outcome] ? [outcomes[res.data.outcome], true] : ['jobFailed', false];
  return [errors[res.error.split(' ')[0]] || 'jobFailed', false];
}

el('add-job-btn').addEventListener('click', async () => {
  const b = el('add-job-btn');
  const out = el('add-job-result');
  b.disabled = true;
  b.textContent = t('addJobBusy');
  out.hidden = true;
  const [key, ok] = await addJob();
  b.disabled = false;
  b.textContent = t('addJob');
  out.textContent = t(key);
  out.className = ok ? '' : 'error';
  out.hidden = false;
});

el('inspect-btn').addEventListener('click', async () => {
  try {
    await inPage({ type: 'TRIGGER_INSPECT' });
    window.close();
  } catch {
    el('add-job-result').textContent = t('noPage');
    el('add-job-result').className = 'error';
    el('add-job-result').hidden = false;
  }
});

el('dashboard-btn').addEventListener('click', async () => {
  const { auth } = await ask({ type: 'GET_STATUS' });
  chrome.tabs.create({ url: auth.serverUrl });
});

el('unpair-btn').addEventListener('click', () => ask({ type: 'DISCONNECT' }));
