// ts/public.ts
var form = document.querySelector("form[data-drop]");
var input = form?.querySelector("input[type=file]");
if (form && input) {
  const send = () => {
    if (!input.files?.length || form.classList.contains("busy")) return;
    form.classList.add("busy");
    const text = form.querySelector("[data-busy]");
    if (text) text.textContent = text.dataset.busy ?? "";
    form.submit();
  };
  input.addEventListener("change", send);
  for (const [type, over] of [["dragenter", true], ["dragleave", false], ["drop", false]]) {
    input.addEventListener(type, () => form.classList.toggle("over", over));
  }
  addEventListener("pageshow", (e) => {
    if (e.persisted) {
      form.classList.remove("busy");
      form.reset();
    }
  });
}
