// Keeps the page up to date while it is open. Nothing changes, and no focus is lost, as long as the state is the same.
setInterval(async () => {
  if (document.hidden) return;
  const answer = await fetch('/').catch(() => null);
  if (!answer || !answer.ok) return;
  const next = new DOMParser().parseFromString(await answer.text(), 'text/html');
  const [here, there] = [document.querySelector('main'), next.querySelector('main')];
  if (there && here.innerHTML !== there.innerHTML) {
    document.title = next.title;
    here.replaceWith(document.adoptNode(there));
  }
}, 5000);
