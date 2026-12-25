// The CV drop of the setup: the file goes up with its real progress, then the page says that it is being read until
// the server answers. Without this script the form sends itself the plain way.

const drop = (): HTMLFormElement | null => document.querySelector<HTMLFormElement>('form[data-cv-form]');

function mark(step: string, state: 'now' | 'done' | ''): void {
  const li = document.querySelector<HTMLElement>(`[data-read="${step}"]`);
  li?.classList.toggle('step-now', state === 'now');
  li?.classList.toggle('step-done', state === 'done');
}

function send(form: HTMLFormElement, file: File): void {
  const reading = document.querySelector<HTMLElement>('[data-reading]');
  const percent = document.querySelector<HTMLElement>('[data-read-percent]');
  const problem = document.querySelector<HTMLElement>('[data-read-error]');
  const fail = (text: string): void => {
    form.hidden = false;
    form.reset();
    if (reading) reading.hidden = true;
    if (problem) {
      problem.textContent = text;
      problem.hidden = false;
    }
  };
  if (problem) problem.hidden = true;
  if (reading) reading.hidden = false;
  form.hidden = true;
  mark('send', 'now');
  mark('read', '');
  const body = new FormData();
  body.append('file', file);
  const req = new XMLHttpRequest();
  req.open('POST', form.action);
  req.setRequestHeader('Accept', 'application/json');
  req.responseType = 'json';
  req.upload.onprogress = (e) => {
    if (e.lengthComputable && percent) percent.textContent = Math.round((e.loaded / e.total) * 100) + ' %';
  };
  req.upload.onload = () => {
    if (percent) percent.textContent = '';
    mark('send', 'done');
    mark('read', 'now');
  };
  req.onload = () => {
    const answer = req.response as { next?: string; error?: string } | null;
    if (req.status === 200 && answer?.next) {
      mark('read', 'done');
      mark('compare', 'now');
      location.assign(answer.next);
      return;
    }
    fail(answer?.error ?? form.dataset.failed ?? '');
  };
  req.onerror = () => fail(form.dataset.failed ?? '');
  req.send(body);
}

document.addEventListener('change', (e) => {
  const input = e.target as HTMLInputElement;
  const form = drop();
  const file = input.files?.[0];
  if (!form || input.form !== form || !file) return;
  send(form, file);
});

for (const type of ['dragover', 'dragleave', 'drop'] as const) {
  document.addEventListener(type, (e) => {
    const form = drop();
    if (!form || form.hidden) return;
    e.preventDefault(); // a file dropped beside the field does not replace the page
    form.querySelector('[data-drop]')?.classList.toggle('drop-over', type === 'dragover');
    const file = (e as DragEvent).dataTransfer?.files[0];
    if (type === 'drop' && file) send(form, file);
  });
}
