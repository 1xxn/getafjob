// Live view island: a run's browser as a canvas over a WebSocket. Every [data-live-view] on the page connects on
// its own and closes when it leaves the page or its folded part (details) closes. While the run waits for the user,
// mouse and keyboard go back to the browser. Texts come from the page, never from this file.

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
  const reg = await navigator.serviceWorker.register('/sw.js', { scope: '/' });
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

// Close codes sent by the server (internal/web/handoff.go).
const NOT_LIVE = 4000;
const WAITING = 4001;
const MAX_FAILURES = 8;

type Mode = 'connecting' | 'waiting' | 'view' | 'interactive' | 'answers' | 'ended' | 'reconnecting' | 'unavailable';

// initLiveView connects the live view in box and returns a function that closes it.
function initLiveView(box: HTMLElement): () => void {
  const canvas = box.querySelector<HTMLCanvasElement>('[data-screen]');
  const statusEl = box.querySelector<HTMLElement>('[data-screen-status]');
  const resumeBtn = box.querySelector<HTMLButtonElement>('[data-resume]');
  const appId = box.dataset.app;
  if (!canvas || !appId) return () => {};
  const ctx2d = canvas.getContext('2d');

  const texts: Record<Mode, string> = {
    connecting: box.dataset.tConnecting ?? '',
    waiting: box.dataset.tWaiting ?? '',
    view: box.dataset.tViewOnly ?? '',
    interactive: box.dataset.tYourTurn ?? '',
    answers: box.dataset.tAnswers ?? '',
    ended: box.dataset.tEnded ?? '',
    reconnecting: box.dataset.tReconnecting ?? '',
    unavailable: box.dataset.tUnavailable ?? '',
  };

  let ws: WebSocket | null = null;
  let failures = 0;
  let stopped = false;
  let interactive = false;
  let timer = 0;

  function setMode(mode: Mode): void {
    box.dataset.mode = mode;
    if (statusEl) statusEl.textContent = texts[mode];
    if (resumeBtn) resumeBtn.hidden = mode !== 'interactive';
    // Field questions are answered on their form: Continue would send no answer and the run would ask again.
  }

  function retry(mode: Mode): void {
    failures++;
    if (failures > MAX_FAILURES) {
      setMode('unavailable');
      return;
    }
    setMode(mode);
    const delay = Math.min(1000 * 2 ** (failures - 1), 15000);
    timer = window.setTimeout(connect, delay);
  }

  function connect(): void {
    if (stopped) return;
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    const sock = new WebSocket(`${proto}//${location.host}/applications/${appId}/screen`, 'getafjob-screencast');
    sock.binaryType = 'blob';
    ws = sock;

    sock.onmessage = async (e: MessageEvent) => {
      if (typeof e.data === 'string') {
        try {
          const msg = JSON.parse(e.data) as { type?: string; interactive?: boolean; answers?: boolean };
          if (msg.type === 'status') {
            interactive = msg.interactive === true;
            setMode(interactive ? (msg.answers === true ? 'answers' : 'interactive') : 'view');
          }
        } catch {
          // ignore malformed status
        }
        return;
      }
      if (!(e.data instanceof Blob) || !ctx2d) return;
      try {
        const bmp = await createImageBitmap(e.data);
        failures = 0;
        if (canvas!.width !== bmp.width || canvas!.height !== bmp.height) {
          canvas!.width = bmp.width;
          canvas!.height = bmp.height;
        }
        ctx2d.drawImage(bmp, 0, 0);
        bmp.close();
      } catch {
        // drop a corrupt frame
      }
    };

    sock.onclose = (ev: CloseEvent) => {
      ws = null;
      interactive = false;
      if (stopped) return;
      if (ev.code === NOT_LIVE || (ev.code === 1000 && ev.reason === 'session ended')) {
        setMode('ended');
        if (box.dataset.onEnd === 'reload') {
          // The run finished or parked: reload once so the page shows the result and evidence.
          stopped = true;
          window.setTimeout(() => {
            if (box.isConnected) location.reload();
          }, 1500);
          return;
        }
        // The browser session ended, the run may go on with a new one (after an answer or an approval): try again
        // now and then. A run that is over is refused at once.
        if (ev.code === NOT_LIVE) {
          stopped = true;
          return;
        }
        failures = Math.max(failures, 3);
        retry('ended');
        return;
      }
      retry(ev.code === WAITING ? 'waiting' : 'reconnecting');
    };
  }

  function send(msg: object): void {
    if (interactive && ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify(msg));
    }
  }

  const point = (e: MouseEvent): { x: number; y: number } => {
    const rect = canvas.getBoundingClientRect();
    return {
      x: ((e.clientX - rect.left) * canvas.width) / rect.width,
      y: ((e.clientY - rect.top) * canvas.height) / rect.height,
    };
  };
  const mouse = (action: string, e: MouseEvent): void => {
    const { x, y } = point(e);
    const button = action === 'mouseMoved' ? 'none' : (['left', 'middle', 'right'][e.button] ?? 'none');
    send({ type: 'mouse', action, x, y, button, clickCount: e.detail || 1 });
  };
  let lastMove = 0;
  canvas.addEventListener('mousemove', (e) => {
    const now = performance.now();
    if (now - lastMove < 50) return; // about 20 moves per second are enough for hover menus
    lastMove = now;
    mouse('mouseMoved', e);
  });
  canvas.addEventListener('mousedown', (e) => {
    canvas.focus();
    mouse('mousePressed', e);
  });
  canvas.addEventListener('mouseup', (e) => mouse('mouseReleased', e));
  canvas.addEventListener('contextmenu', (e) => e.preventDefault());
  const key = (action: string, e: KeyboardEvent): void => {
    if (!interactive) return;
    send({
      type: 'key',
      action,
      key: e.key,
      code: e.code,
      text: action === 'keyDown' && e.key.length === 1 ? e.key : '',
      windowsVirtualKeyCode: e.keyCode,
    });
    e.preventDefault();
  };
  canvas.addEventListener('keydown', (e) => key('keyDown', e));
  canvas.addEventListener('keyup', (e) => key('keyUp', e));
  resumeBtn?.addEventListener('click', () => send({ type: 'resume' }));

  const stop = (): void => {
    stopped = true;
    window.clearTimeout(timer);
    ws?.close();
  };
  window.addEventListener('pagehide', stop);

  setMode('connecting');
  connect();
  return stop;
}

// --- binding after every swap ---

const views = new Map<HTMLElement, () => void>();

function bindViews(): void {
  const shown = (box: HTMLElement) => box.isConnected && !box.closest('details:not([open])');
  for (const [box, stop] of views) {
    if (!shown(box)) {
      stop();
      views.delete(box);
    }
  }
  for (const box of document.querySelectorAll<HTMLElement>('[data-live-view]')) {
    if (!views.has(box) && shown(box)) views.set(box, initLiveView(box));
  }
}

// A view inside a folded part connects when the part opens and closes with it.
document.addEventListener('toggle', bindViews, true);

// Push messages reach the user while a browser still waits for them. Today offers them once per browser; the
// notification settings have the same button for later.
const PUSH_LATER = 'push-later';

// The mark sits on the root element, so a live update of Today does not hide and show the offer again.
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

function bind(): void {
  bindViews();
  offerPush();
}

document.addEventListener('htmx:after:settle', bind);
if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', bind);
} else {
  bind();
}
