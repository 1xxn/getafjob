// ts/console.ts
document.addEventListener("keydown", (e) => {
  if (e.key !== "/" || e.ctrlKey || e.metaKey || e.altKey) return;
  const at = e.target;
  if (at.isContentEditable || at.matches("input, textarea, select")) return;
  const fields = [...document.querySelectorAll("[data-search-key]")];
  const field = fields.find((f) => f.checkVisibility());
  if (!field) return;
  e.preventDefault();
  field.focus();
  field.select();
});
document.addEventListener("change", (e) => {
  const select = e.target;
  if (select instanceof HTMLSelectElement && select.form?.hasAttribute("data-filters")) select.form.requestSubmit();
});
document.addEventListener("htmx:before:swap", () => {
  const menu = document.getElementById("con-side");
  if (menu?.matches(":popover-open")) menu.hidePopover();
});
function snippets() {
  document.querySelector("[data-snippets]")?.removeAttribute("hidden");
}
document.addEventListener("htmx:after:settle", snippets);
snippets();
document.addEventListener("click", (e) => {
  const by = e.target.closest("[data-insert]");
  if (!by) return;
  const field = document.getElementById(by.dataset.insert ?? "");
  if (!field) return;
  const text = by.dataset.text ?? "";
  const before = field.value.slice(0, field.selectionStart);
  field.setRangeText((before && !before.endsWith("\n") ? "\n\n" : "") + text, field.selectionStart, field.selectionEnd, "end");
  field.focus();
});
