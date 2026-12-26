// Push messages: one tap turns them on for this browser.
import { registerWorker } from './worker';

function urlBase64ToUint8Array(base64String: string): Uint8Array {
  const padding = '='.repeat((4 - (base64String.length % 4)) % 4);
  const base64 = (base64String + padding).replace(/-/g, '+').replace(/_/g, '/');
  const raw = atob(base64);
  const out = new Uint8Array(raw.length);
  for (let i = 0; i < raw.length; i++) {
    out[i] = raw.charCodeAt(i);
  }
  return out;
}

async function enablePush(): Promise<boolean> {
  if (!('serviceWorker' in navigator) || !('PushManager' in window)) return false;
  const reg = await registerWorker();
  const keyRes = await fetch('/push/key');
  if (!keyRes.ok) return false;
  const { publicKey } = (await keyRes.json()) as { publicKey?: string };
  if (!publicKey) return false;
  const sub = await reg.pushManager.subscribe({
    userVisibleOnly: true,
    applicationServerKey: urlBase64ToUint8Array(publicKey),
  });
  const res = await fetch('/push/subscribe', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(sub.toJSON()),
  });
  return res.ok;
}

// Push messages reach the user while a browser still waits for them. The first page offers them once per
// browser; the settings have the same button for later.
const PUSH_LATER = 'push-later';

// The mark sits on the root element, so a live update of the page does not hide and show the offer again.
function offerPush(): void {
  const able = 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window;
  const open = able && Notification.permission === 'default' && localStorage.getItem(PUSH_LATER) === null;
  document.documentElement.toggleAttribute('data-offer-push', open);
}

document.addEventListener('click', (e) => {
  const at = e.target as Element;
  if (at.closest('[data-push-later]')) {
    localStorage.setItem(PUSH_LATER, '1');
    offerPush();
    return;
  }
  const push = at.closest<HTMLElement>('[data-push]');
  if (!push) return;
  enablePush().then(
    (on) => {
      const label = push.querySelector('span');
      if (on && label) label.textContent = push.dataset.done ?? '';
    },
    () => undefined, // denied or cut off: the button stays, the user can try again
  );
});

document.addEventListener('htmx:after:settle', offerPush);
offerPush();
