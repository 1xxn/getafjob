// Live view island: a run's browser as a canvas over a WebSocket. Every [data-live-view] on the page connects on
// its own and closes when it leaves the page or its folded part (details) closes. While the run waits for the user,
// mouse, touch and keyboard go back to the browser: one finger is the mouse, two fingers move and enlarge the page.
// With data-mini it is only a small picture. Texts come from the page, never from this file.

// Close codes sent by the server (internal/web/live.go).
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
  if (!canvas || !appId) return () => undefined;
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
        canvas!.hidden = false; // the small picture shows only once there is one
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

  const stop = (): void => {
    stopped = true;
    window.clearTimeout(timer);
    ws?.close();
  };
  window.addEventListener('pagehide', stop);
  setMode('connecting');
  connect();
  if (box.hasAttribute('data-mini')) return stop;

  const point = (e: MouseEvent): { x: number; y: number } => {
    const rect = canvas.getBoundingClientRect();
    return {
      x: ((e.clientX - rect.left) * canvas.width) / rect.width,
      y: ((e.clientY - rect.top) * canvas.height) / rect.height,
    };
  };
  const buttons = ['left', 'middle', 'right'];
  const mouse = (action: string, e: PointerEvent): void => {
    const { x, y } = point(e);
    // While a button is held a move drags: sliders need it.
    const button = action === 'mouseMoved' ? (e.buttons & 1 ? 'left' : 'none') : (buttons[e.button] ?? 'none');
    send({ type: 'mouse', action, x, y, button, clickCount: action === 'mouseMoved' ? 0 : 1 });
  };
  let lastMove = 0;
  canvas.addEventListener('pointermove', (e) => {
    const now = performance.now();
    if (now - lastMove < 50 && !(e.buttons & 1)) return; // about 20 moves per second are enough for hover menus
    lastMove = now;
    mouse('mouseMoved', e);
  });
  canvas.addEventListener('pointerdown', (e) => {
    canvas.focus({ preventScroll: true });
    canvas.setPointerCapture(e.pointerId);
    if (e.pointerType !== 'mouse') mouse('mouseMoved', e); // a finger arrives where it touches
    mouse('mousePressed', e);
  });
  canvas.addEventListener('pointerup', (e) => mouse('mouseReleased', e));
  canvas.addEventListener('pointercancel', (e) => mouse('mouseReleased', e));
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

  // The keyboard of a phone opens on a field, not on a picture: what is typed there goes on letter by letter.
  const keys = box.querySelector<HTMLInputElement>('[data-screen-keys]');
  const press = (k: string, code: string, vk: number, text: string): void => {
    for (const action of ['keyDown', 'keyUp']) {
      send({ type: 'key', action, key: k, code, text: action === 'keyDown' ? text : '', windowsVirtualKeyCode: vk });
    }
  };
  keys?.addEventListener('input', (e) => {
    if ((e as InputEvent).inputType === 'deleteContentBackward') press('Backspace', 'Backspace', 8, '');
    for (const c of (e as InputEvent).data ?? '') press(c, '', c.toUpperCase().charCodeAt(0), c);
    keys.value = ' '; // so that deleting still tells
  });
  keys?.addEventListener('keydown', (e) => {
    if (e.key !== 'Enter') return;
    e.preventDefault();
    press('Enter', 'Enter', 13, '\r');
  });

  zoom(box, canvas);
  return stop;
}

// zoom enlarges the picture inside its frame; the frame scrolls.
const LEVELS = [100, 150, 200, 300];

function zoom(box: HTMLElement, canvas: HTMLCanvasElement): void {
  const view = box.querySelector<HTMLElement>('[data-screen-view]');
  const larger = box.querySelector<HTMLButtonElement>('[data-zoom="in"]');
  const smaller = box.querySelector<HTMLButtonElement>('[data-zoom="out"]');
  if (!view || !larger || !smaller) return;
  let level = 0;
  const show = (next: number): void => {
    const x = (view.scrollLeft + view.clientWidth / 2) / view.scrollWidth;
    const y = (view.scrollTop + view.clientHeight / 2) / view.scrollHeight;
    level = Math.min(Math.max(next, 0), LEVELS.length - 1);
    canvas.style.width = LEVELS[level] + '%';
    view.scrollTo(x * view.scrollWidth - view.clientWidth / 2, y * view.scrollHeight - view.clientHeight / 2);
    smaller.hidden = level === 0;
    larger.hidden = level === LEVELS.length - 1;
  };
  larger.addEventListener('click', () => show(level + 1));
  smaller.addEventListener('click', () => show(level - 1));
  if (view.clientWidth < 600) show(1); // on a phone the page starts larger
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

document.addEventListener('htmx:after:settle', bindViews);
bindViews();
