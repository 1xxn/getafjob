const t = (key, ...args) => chrome.i18n.getMessage(key, args);
const el = (id) => document.getElementById(id);
const ask = (msg) => chrome.runtime.sendMessage(msg);

document.documentElement.lang = chrome.i18n.getUILanguage();
for (const e of document.querySelectorAll('[data-t]')) e.textContent = t(e.dataset.t);

function show(auth) {
  const on = Boolean(auth && auth.token);
  el('unpaired-view').hidden = on;
  el('paired-view').hidden = !on;
  if (on) el('connected-as').textContent = t('connectedAs', auth.userName || '', new URL(auth.serverUrl).host);
}

ask({ type: 'GET_STATUS' }).then((res) => show(res.auth));

// Only a server on this computer may do without encryption.
function origin(text) {
  const u = new URL(text.includes('://') ? text : `https://${text}`);
  if (u.protocol !== 'https:' && !['localhost', '127.0.0.1'].includes(u.hostname)) throw new Error('https');
  return u.origin;
}

el('pair-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const fail = (key) => {
    el('pair-error').textContent = t(key);
    el('pair-error').hidden = false;
    el('pair-btn').disabled = false;
  };
  el('pair-error').hidden = true;
  el('pair-btn').disabled = true;
  let serverUrl;
  try {
    serverUrl = origin(el('server-url').value.trim());
  } catch {
    fail('badAddress');
    return;
  }
  // The browser asks the user whether the extension may talk to this one address.
  if (!(await chrome.permissions.request({ origins: [`${serverUrl}/*`] }))) {
    fail('notAllowed');
    return;
  }
  const res = await ask({ type: 'PAIR', serverUrl, code: el('pair-code').value.trim() });
  if (!res.success) {
    fail('badCode');
    return;
  }
  show((await ask({ type: 'GET_STATUS' })).auth);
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

el('unpair-btn').addEventListener('click', async () => {
  await ask({ type: 'UNPAIR' });
  show(null);
});
