// ts/live.ts
var NOT_LIVE = 4e3;
var WAITING = 4001;
var MAX_FAILURES = 8;
function initLiveView(box) {
  const canvas = box.querySelector("[data-screen]");
  const statusEl = box.querySelector("[data-screen-status]");
  const resumeBtn = box.querySelector("[data-resume]");
  const appId = box.dataset.app;
  if (!canvas || !appId) return () => void 0;
  const ctx2d = canvas.getContext("2d");
  const texts = {
    connecting: box.dataset.tConnecting ?? "",
    waiting: box.dataset.tWaiting ?? "",
    view: box.dataset.tViewOnly ?? "",
    interactive: box.dataset.tYourTurn ?? "",
    answers: box.dataset.tAnswers ?? "",
    ended: box.dataset.tEnded ?? "",
    reconnecting: box.dataset.tReconnecting ?? "",
    unavailable: box.dataset.tUnavailable ?? ""
  };
  let ws = null;
  let failures = 0;
  let stopped = false;
  let interactive = false;
  let timer = 0;
  function setMode(mode) {
    box.dataset.mode = mode;
    if (statusEl) statusEl.textContent = texts[mode];
    if (resumeBtn) resumeBtn.hidden = mode !== "interactive";
  }
  function retry(mode) {
    failures++;
    if (failures > MAX_FAILURES) {
      setMode("unavailable");
      return;
    }
    setMode(mode);
    const delay = Math.min(1e3 * 2 ** (failures - 1), 15e3);
    timer = window.setTimeout(connect, delay);
  }
  function connect() {
    if (stopped) return;
    const proto = location.protocol === "https:" ? "wss:" : "ws:";
    const sock = new WebSocket(`${proto}//${location.host}/applications/${appId}/screen`, "getafjob-screencast");
    sock.binaryType = "blob";
    ws = sock;
    sock.onmessage = async (e) => {
      if (typeof e.data === "string") {
        try {
          const msg = JSON.parse(e.data);
          if (msg.type === "status") {
            interactive = msg.interactive === true;
            setMode(interactive ? msg.answers === true ? "answers" : "interactive" : "view");
          }
        } catch {
        }
        return;
      }
      if (!(e.data instanceof Blob) || !ctx2d) return;
      try {
        const bmp = await createImageBitmap(e.data);
        failures = 0;
        if (canvas.width !== bmp.width || canvas.height !== bmp.height) {
          canvas.width = bmp.width;
          canvas.height = bmp.height;
        }
        ctx2d.drawImage(bmp, 0, 0);
        bmp.close();
        canvas.hidden = false;
      } catch {
      }
    };
    sock.onclose = (ev) => {
      ws = null;
      interactive = false;
      if (stopped) return;
      if (ev.code === NOT_LIVE || ev.code === 1e3 && ev.reason === "session ended") {
        setMode("ended");
        if (box.dataset.onEnd === "reload") {
          stopped = true;
          window.setTimeout(() => {
            if (box.isConnected) location.reload();
          }, 1500);
          return;
        }
        if (ev.code === NOT_LIVE) {
          stopped = true;
          return;
        }
        failures = Math.max(failures, 3);
        retry("ended");
        return;
      }
      retry(ev.code === WAITING ? "waiting" : "reconnecting");
    };
  }
  function send(msg) {
    if (interactive && ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify(msg));
    }
  }
  const stop = () => {
    stopped = true;
    window.clearTimeout(timer);
    ws?.close();
  };
  window.addEventListener("pagehide", stop);
  setMode("connecting");
  connect();
  if (box.hasAttribute("data-mini")) return stop;
  const point = (e) => {
    const rect = canvas.getBoundingClientRect();
    return {
      x: (e.clientX - rect.left) * canvas.width / rect.width,
      y: (e.clientY - rect.top) * canvas.height / rect.height
    };
  };
  const buttons = ["left", "middle", "right"];
  const mouse = (action, e) => {
    const { x, y } = point(e);
    const button = action === "mouseMoved" ? e.buttons & 1 ? "left" : "none" : buttons[e.button] ?? "none";
    send({ type: "mouse", action, x, y, button, clickCount: action === "mouseMoved" ? 0 : 1 });
  };
  let lastMove = 0;
  canvas.addEventListener("pointermove", (e) => {
    const now = performance.now();
    if (now - lastMove < 50 && !(e.buttons & 1)) return;
    lastMove = now;
    mouse("mouseMoved", e);
  });
  canvas.addEventListener("pointerdown", (e) => {
    canvas.focus({ preventScroll: true });
    canvas.setPointerCapture(e.pointerId);
    if (e.pointerType !== "mouse") mouse("mouseMoved", e);
    mouse("mousePressed", e);
  });
  canvas.addEventListener("pointerup", (e) => mouse("mouseReleased", e));
  canvas.addEventListener("pointercancel", (e) => mouse("mouseReleased", e));
  canvas.addEventListener("contextmenu", (e) => e.preventDefault());
  const key = (action, e) => {
    if (!interactive) return;
    send({
      type: "key",
      action,
      key: e.key,
      code: e.code,
      text: action === "keyDown" && e.key.length === 1 ? e.key : "",
      windowsVirtualKeyCode: e.keyCode
    });
    e.preventDefault();
  };
  canvas.addEventListener("keydown", (e) => key("keyDown", e));
  canvas.addEventListener("keyup", (e) => key("keyUp", e));
  resumeBtn?.addEventListener("click", () => send({ type: "resume" }));
  const keys = box.querySelector("[data-screen-keys]");
  const press = (k, code, vk, text) => {
    for (const action of ["keyDown", "keyUp"]) {
      send({ type: "key", action, key: k, code, text: action === "keyDown" ? text : "", windowsVirtualKeyCode: vk });
    }
  };
  keys?.addEventListener("input", (e) => {
    if (e.inputType === "deleteContentBackward") press("Backspace", "Backspace", 8, "");
    for (const c of e.data ?? "") press(c, "", c.toUpperCase().charCodeAt(0), c);
    keys.value = " ";
  });
  keys?.addEventListener("keydown", (e) => {
    if (e.key !== "Enter") return;
    e.preventDefault();
    press("Enter", "Enter", 13, "\r");
  });
  zoom(box, canvas);
  return stop;
}
var LEVELS = [100, 150, 200, 300];
function zoom(box, canvas) {
  const view = box.querySelector("[data-screen-view]");
  const larger = box.querySelector('[data-zoom="in"]');
  const smaller = box.querySelector('[data-zoom="out"]');
  if (!view || !larger || !smaller) return;
  let level = 0;
  const show = (next) => {
    const x = (view.scrollLeft + view.clientWidth / 2) / view.scrollWidth;
    const y = (view.scrollTop + view.clientHeight / 2) / view.scrollHeight;
    level = Math.min(Math.max(next, 0), LEVELS.length - 1);
    canvas.style.width = LEVELS[level] + "%";
    view.scrollTo(x * view.scrollWidth - view.clientWidth / 2, y * view.scrollHeight - view.clientHeight / 2);
    smaller.hidden = level === 0;
    larger.hidden = level === LEVELS.length - 1;
  };
  larger.addEventListener("click", () => show(level + 1));
  smaller.addEventListener("click", () => show(level - 1));
  if (view.clientWidth < 600) show(1);
}
var views = /* @__PURE__ */ new Map();
function bindViews() {
  const shown = (box) => box.isConnected && !box.closest("details:not([open])");
  for (const [box, stop] of views) {
    if (!shown(box)) {
      stop();
      views.delete(box);
    }
  }
  for (const box of document.querySelectorAll("[data-live-view]")) {
    if (!views.has(box) && shown(box)) views.set(box, initLiveView(box));
  }
}
document.addEventListener("toggle", bindViews, true);
document.addEventListener("htmx:after:settle", bindViews);
bindViews();
