// The box for the CV on the start page: a file is sent as soon as it is there. Without this script the box shows a
// button for it.
const form = document.querySelector<HTMLFormElement>("form[data-drop]");
const input = form?.querySelector<HTMLInputElement>("input[type=file]");
if (form && input) {
  const send = () => {
    if (!input.files?.length || form.classList.contains("busy")) return;
    form.classList.add("busy");
    const text = form.querySelector<HTMLElement>("[data-busy]");
    if (text) text.textContent = text.dataset.busy ?? "";
    form.submit();
  };
  input.addEventListener("change", send);
  for (const [type, over] of [["dragenter", true], ["dragleave", false], ["drop", false]] as const) {
    input.addEventListener(type, () => form.classList.toggle("over", over));
  }
  // Back from the next page the browser may show this one as it was left.
  addEventListener("pageshow", (e) => {
    if (e.persisted) {
      form.classList.remove("busy");
      form.reset();
    }
  });
}
