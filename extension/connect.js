// Connecting the extension with an account: with a click on the page of getafjob that offers it, or with a code.
import { FORMS, sitePattern, wanted } from './sites.js';
import { call, forget, work } from './work.js';

// The name of this browser in the settings, e.g. "Microsoft Edge".
function browserName() {
  const brand = navigator.userAgentData?.brands.map((b) => b.brand).find((b) => b !== 'Chromium' && !/not/i.test(b));
  return (brand || 'Chromium').slice(0, 60);
}

async function system() {
  const { os } = await chrome.runtime.getPlatformInfo();
  return { win: 'windows', mac: 'macos', cros: 'chromeos' }[os] || 'linux';
}

// Runs in the page of getafjob, as the user who is signed in there.
async function askPage() {
  const form = document.querySelector('form[data-getafjob-connect]');
  if (!form) return null;
  const res = await fetch(form.action, { method: 'POST', body: new URLSearchParams(new FormData(form)), headers: { Accept: 'application/json' }, redirect: 'error' });
  return res.ok ? (await res.json()).code : null;
}

async function pair(serverUrl, code) {
  if (!(await chrome.permissions.contains({ origins: [sitePattern(serverUrl)] }))) return 'notAllowed';
  let res;
  try {
    res = await call(serverUrl, '', 'DeviceService/Pair', { code, name: browserName(), system: await system(),
      version: chrome.runtime.getManifest().version, extension: true });
  } catch (err) {
    return err.status === 429 ? 'tooManyTries' : 'badCode';
  }
  await chrome.storage.local.set({ serverUrl, token: res.token, paused: false });
  work();
  return '';
}

let running = null;

// Connects with a code or, without one, with the page in a tab. It returns "" or the key of what went wrong.
export function connect({ serverUrl, code, tab }) {
  running ??= (async () => {
    try {
      if (code) return await pair(serverUrl, code);
      const at = await chrome.tabs.get(tab);
      if (!at.url || new URL(at.url).origin !== serverUrl) return 'notAllowed'; // it moved on, or access was refused
      const [res] = await chrome.scripting.executeScript({ target: { tabId: tab }, func: askPage });
      if (!res?.result) return 'badCode';
      const fault = await pair(serverUrl, res.result);
      if (!fault) await chrome.tabs.reload(tab);
      return fault;
    } catch {
      return 'badCode';
    } finally {
      running = null;
      await chrome.storage.session.remove('connecting');
    }
  })();
  return running;
}

export async function disconnect() {
  const { serverUrl, token } = await chrome.storage.local.get(['serverUrl', 'token']);
  if (token) await call(serverUrl, token, 'DeviceService/Leave', {}).catch(() => {});
  await forget();
  await chrome.permissions.remove({ origins: serverUrl ? wanted(serverUrl) : FORMS }).catch(() => {});
}

// The question of the browser can close the popup; what it began goes on here.
chrome.permissions.onAdded.addListener(async () => {
  const { connecting } = await chrome.storage.session.get('connecting');
  if (connecting) await connect(connecting);
});
