// Service worker of the getafjob extension: talks to the server, and saves a job from the menu of a page.

async function getAuth() {
  const data = await chrome.storage.local.get(['serverUrl', 'token', 'userId', 'userName']);
  return data;
}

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

// The name of this browser in the settings, e.g. "Microsoft Edge, Windows". The user agent is longer than the server takes.
function browserName() {
  const data = navigator.userAgentData;
  const brand = data && data.brands.map((b) => b.brand).find((b) => b !== 'Chromium' && !/not/i.test(b));
  return [brand || 'Chromium', data && data.platform].filter(Boolean).join(', ').slice(0, 100);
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
          sendResponse({ success: true, paired: Boolean(auth.token), auth });
          break;
        }

        case 'PAIR': {
          const base = msg.serverUrl.replace(/\/+$/, '');
          const pairUrl = `${base}/api/v1/assist/pair`;
          const res = await fetch(pairUrl, {
            method: 'POST',
            headers: {
              'Content-Type': 'application/json',
              'Accept': 'application/json',
            },
            body: JSON.stringify({
              code: msg.code,
              client_name: browserName(),
            }),
          });

          if (!res.ok) {
            let err = `Pairing failed (${res.status})`;
            try {
              const prob = await res.json();
              if (prob.code) err = prob.code;
            } catch (_) {}
            sendResponse({ success: false, error: err });
            return;
          }

          const data = await res.json();
          await chrome.storage.local.set({
            serverUrl: base,
            token: data.token,
            userId: data.user_id,
            userName: data.user_name,
          });
          sendResponse({ success: true, data });
          break;
        }

        case 'UNPAIR': {
          const { serverUrl } = await getAuth();
          await chrome.storage.local.remove(['serverUrl', 'token', 'userId', 'userName']);
          if (serverUrl) await chrome.permissions.remove({ origins: [`${new URL(serverUrl).origin}/*`] }).catch(() => {});
          sendResponse({ success: true });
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
