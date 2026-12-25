// Shared by the fixtures: collects a form and sends it to /submit, then shows what the site shows afterwards.
function values(root) {
  const out = {};
  for (const el of root.querySelectorAll("input, select, textarea")) {
    const key = el.name || el.id;
    if (!key || el.type === "submit" || el.type === "button") continue;
    if (el.type === "file") out[key] = [...(out[key] || []), ...[...el.files].map((f) => f.name)];
    else if (el.type === "checkbox") out[key] = el.checked;
    else if (el.type === "radio") { if (el.checked) out[key] = el.value; }
    else if (el.type === "password") out[key] = el.value.length;
    else out[key] = el.tagName === "SELECT" && el.selectedOptions[0] ? el.selectedOptions[0].text : el.value;
  }
  return out;
}
function missing(root) {
  return [...root.querySelectorAll("[data-needed]")].filter((el) => el.offsetParent !== null || el.type === "file" || el.tagName === "SELECT")
    .filter((el) => el.type === "file" ? !el.files.length : el.type === "checkbox" ? !el.checked : el.type === "radio"
      ? !root.querySelector(`input[name="${el.name}"]:checked`) : !el.value.trim());
}
function complain(root) {
  root.querySelectorAll(".field-error").forEach((e) => e.remove());
  const bad = missing(root);
  for (const el of bad) {
    el.setAttribute("aria-invalid", "true");
    el.insertAdjacentHTML("afterend", '<div class="field-error" role="alert">Bitte dieses Feld ausfüllen</div>');
  }
  return bad.length > 0;
}
async function send(root, thanks, extra) {
  if (complain(root)) return false;
  await fetch("/submit", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ ...values(root), ...extra }) });
  document.body.innerHTML = `<main><h1>${thanks}</h1></main>`;
  return true;
}
