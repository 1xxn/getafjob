// Service worker of the getafjob extension: talks to the server, and saves a job from the menu of a page. Applications from
// this browser are in work.js.
import { connect, disconnect } from './connect.js';
import { pause, show } from './work.js';

const getAuth = () => chrome.storage.local.get(['serverUrl', 'token', 'paused', 'last']);

async function apiRequest(endpoint, method = 'GET', body = null) {
  const { serverUrl, token } = await getAuth();
  if (!serverUrl) {
    throw new Error('Not paired with a getafjob server');
  }

  const base = serverUrl.replace(/\/+$/, '');
  const url = `${base}/api/v1${endpoint}`;

  const headers = {
    'Accept': 'application/json',
  };
  if (token) {
    headers['Authorization'] = `Bearer ${token}`;
  }
  if (body) {
    headers['Content-Type'] = 'application/json';
  }

  const res = await fetch(url, {
    method,
    headers,
    body: body ? JSON.stringify(body) : null,
  });

  if (!res.ok) {
    let errDetail = `HTTP ${res.status}`;
    try {
      const prob = await res.json();
      if (prob.code) {
        errDetail = `${prob.code} (status ${prob.status})`;
      }
    } catch (_) {}
    throw new Error(errDetail);
  }

  return res.json();
}

const saveJob = (url, page) => apiRequest('/assist/jobs', 'POST', { url, page });

chrome.runtime.onInstalled.addListener(() => {
  chrome.contextMenus.create({ id: 'save-job', title: chrome.i18n.getMessage('addJob'), contexts: ['page', 'selection'],
    documentUrlPatterns: ['https://*/*', 'http://*/*'] });
});

// The answer to a job saved from the menu, on the icon for a few seconds.
async function badge(tabId, key, ok) {
  await chrome.action.setBadgeBackgroundColor({ tabId, color: ok ? '#4a46c8' : '#b3261e' });
  await chrome.action.setBadgeText({ tabId, text: ok ? '\u2713' : '!' });
  await chrome.action.setTitle({ tabId, title: chrome.i18n.getMessage(key) });
  setTimeout(() => chrome.action.setBadgeText({ tabId, text: '' }).catch(() => {}), 6000);
}

const JOB_OUTCOMES = { new: 'jobNew', known: 'jobKnown', hidden: 'jobHidden' };
const JOB_ERRORS = { 'import.no_job': 'jobNone', 'import.invalid_url': 'jobInvalid', 'import.page_too_large': 'jobTooLarge' };

// Saves the job of the page in a tab and returns what came of it, as the key of a text.
async function saveFromPage(tab) {
  if (!(await getAuth()).token) return 'notConnected';
  try {
    await chrome.scripting.executeScript({ target: { tabId: tab.id }, files: ['content/content.js'] });
    const job = await chrome.tabs.sendMessage(tab.id, { type: 'COLLECT_JOB' });
    if (!job.success) return 'jobTooLarge';
    const res = await saveJob(job.url, job.page);
    return JOB_OUTCOMES[res.outcome] || 'jobFailed';
  } catch (err) {
    return JOB_ERRORS[String(err.message).split(' ')[0]] || 'jobFailed';
  }
}

chrome.contextMenus.onClicked.addListener(async (info, tab) => {
  if (info.menuItemId !== 'save-job' || !tab || !tab.id) return;
  const key = await saveFromPage(tab);
  await badge(tab.id, key, Object.values(JOB_OUTCOMES).includes(key));
});

chrome.runtime.onMessage.addListener((msg, sender, sendResponse) => {
  (async () => {
    try {
      switch (msg.type) {
        case 'GET_STATUS': {
          const auth = await getAuth();
          sendResponse({ success: true, paired: Boolean(auth.token), auth, now: await chrome.storage.session.get(['run', 'hold', 'about']) });
          break;
        }

        case 'CONNECT':
        case 'DISCONNECT':
        case 'PAUSE':
        case 'SHOW': {
          if (sender.tab) { // the popup only, never a page
            sendResponse({ success: false, error: 'not_allowed' });
            break;
          }
          let error = '';
          if (msg.type === 'CONNECT') error = await connect({ serverUrl: msg.serverUrl, code: msg.code, tab: msg.tab });
          else if (msg.type === 'DISCONNECT') await disconnect();
          else if (msg.type === 'PAUSE') await pause(msg.on);
          else await show();
          sendResponse({ success: !error, error });
          break;
        }

        case 'INSPECT': {
          const res = await apiRequest('/assist/inspect', 'POST', {
            url: msg.url,
            title: msg.title,
            fields: msg.fields,
          });
          sendResponse({ success: true, data: res });
          break;
        }

        case 'SUBMIT': {
          const res = await apiRequest('/assist/submit', 'POST', {
            url: msg.url,
            company: msg.company,
            title: msg.title,
            fields_filled: msg.fieldsFilled,
            approved: msg.approved,
            notes: msg.notes,
          });
          sendResponse({ success: true, data: res });
          break;
        }

        case 'IMPORT_JOB': {
          // Only the popup sends a job, after the user's click there (#686); content scripts never do.
          if (sender.tab) {
            sendResponse({ success: false, error: 'not_allowed' });
            break;
          }
          const res = await saveJob(msg.url, msg.page);
          sendResponse({ success: true, data: res });
          break;
        }

        case 'GET_PROFILE': {
          const res = await apiRequest('/assist/profile', 'GET');
          sendResponse({ success: true, data: res });
          break;
        }

        case 'GET_APPROVALS': {
          const res = await apiRequest('/assist/approvals', 'GET');
          sendResponse({ success: true, data: res });
          break;
        }

        case 'DECIDE_APPROVAL': {
          const res = await apiRequest(`/assist/approvals/${msg.id}/decide`, 'POST', {
            decision: msg.decision,
          });
          sendResponse({ success: true, data: res });
          break;
        }

        default:
          sendResponse({ success: false, error: 'Unknown message type' });
      }
    } catch (err) {
      sendResponse({ success: false, error: err.message });
    }
  })();

  return true; // async sendResponse
});
