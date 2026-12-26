// Written by go generate ./internal/runner/browser: the functions the server may call in the page of a form, and no others.
globalThis.gajPage = {
activate: (id) => { const el = ((id) => {
  const walk = (root) => {
    const hit = root.querySelector('[data-gaj="' + CSS.escape(id) + '"]');
    if (hit) return hit;
    for (const el of root.querySelectorAll("*")) {
      if (el.shadowRoot) { const f = walk(el.shadowRoot); if (f) return f; }
    }
    return null;
  };
  return walk(document);
})(id); if (el) el.click(); return !!el; },
blur: () => {
  const el = document.activeElement;
  if (!el || !el.blur || el === document.body) return;
  el.blur();
  if (!document.hasFocus()) {
    el.dispatchEvent(new FocusEvent("blur"));
    el.dispatchEvent(new FocusEvent("focusout", { bubbles: true, composed: true }));
  }
},
checked: (id) => {
  const el = ((id) => {
  const walk = (root) => {
    const hit = root.querySelector('[data-gaj="' + CSS.escape(id) + '"]');
    if (hit) return hit;
    for (const el of root.querySelectorAll("*")) {
      if (el.shadowRoot) { const f = walk(el.shadowRoot); if (f) return f; }
    }
    return null;
  };
  return walk(document);
})(id);
  if (!el) return null;
  if (typeof el.checked === "boolean" && el.type !== "submit") return el.checked;
  const s = el.getAttribute("aria-checked") || el.getAttribute("aria-pressed");
  return s === null ? null : s === "true";
},
extract: // Runs in every frame. Finds all operable form elements (also inside open shadow roots), gives them stable IDs
// (data-gaj) and returns label, kind, options, required state and current value, plus buttons, errors and
// CAPTCHA signals.
(frameIndex) => {
  const W = window;
  if (!W.__gaj) W.__gaj = { n: 0, byKey: {} };
  if (!W.__gaj.byKey) W.__gaj.byKey = {};
  const PREFIX = `${frameIndex}-`;
  const clean = (s) => (s || "").replace(/\s+/g, " ").trim();
  const textOf = (el) => (el ? clean(el.innerText || el.textContent || "") : "");

  const all = [];
  const walk = (root) => {
    for (const el of root.querySelectorAll("*")) {
      all.push(el);
      if (el.shadowRoot) walk(el.shadowRoot);
    }
  };
  walk(document);

  const styleHidden = (el) => {
    for (let e = el; e && e.nodeType === 1; e = e.parentElement || (e.getRootNode && e.getRootNode().host)) {
      const st = getComputedStyle(e);
      if (st.display === "none" || st.visibility === "hidden") return true;
      if (e === document.body) break;
    }
    return false;
  };
  const seen = new Map(); // nothing moves while the script runs
  const visible = (el) => {
    if (!el || !el.isConnected) return false;
    if (!seen.has(el)) {
      const r = el.getBoundingClientRect();
      seen.set(el, r.width > 2 && r.height > 2 && !styleHidden(el));
    }
    return seen.get(el);
  };
  const lookup = (root, id) => {
    try {
      return (root.getElementById && root.getElementById(id)) || document.getElementById(id);
    } catch (e) {
      return null;
    }
  };
  // Styled radios and checkboxes hide the input itself; their label or the drawn box stands for it.
  const shown = (el) => visible(el) || Array.from(el.labels || []).some(visible) || visible(el.closest('label, [role="radio"], [role="checkbox"]')) ||
    (el.getAttribute("aria-labelledby") || "").split(/\s+/).some((id) => id && visible(lookup(el.getRootNode(), id)));
  // Helper inputs for screen readers or validation (e.g. react-select "requiredInput") are not real inputs.
  const ariaHidden = (el) => el.getAttribute("aria-hidden") === "true" || !!(el.closest && el.closest('[aria-hidden="true"]'));
  const shimInput = (el) => el.tabIndex < 0 && parseFloat(getComputedStyle(el).opacity || "1") === 0;
  // File inputs are often invisible themselves; inside a hidden form section they do not belong to the page yet.
  const inHiddenSection = (el) => {
    for (let e = el.parentElement; e && e !== document.body; e = e.parentElement) {
      const st = getComputedStyle(e);
      if (st.display === "none" || st.visibility === "hidden") {
        return e.querySelectorAll('input:not([type="file"]):not([type="hidden"]), textarea, select').length > 0;
      }
    }
    return false;
  };
  // The form of an application asks who somebody is or takes a file; nothing in it belongs to a cookie banner, whatever
  // its classes are called.
  const personForms = new Map();
  const inPersonForm = (el) => {
    const f = el.form || (el.closest && el.closest("form"));
    if (!f) return false;
    if (!personForms.has(f)) {
      personForms.set(f, !!f.querySelector('input[type="file"], input[type="email"], input[type="password"], input[type="tel"], textarea') || f.querySelectorAll('input[type="text"], input:not([type])').length > 2);
    }
    return personForms.get(f);
  };
  const COOKIE_RX = /cookie|consent|gdpr|dsgvo|onetrust|usercentrics|didomi|cookiebot|sp_message|truste|borlabs|klaro|iubenda|cmpbox|cmpwrapper|cmplz|cc-banner|cc-window|cookiefirst|axeptio|\bccm-/i;
  const inCookieBanner = (el) => {
    if (inPersonForm(el)) return false;
    for (let e = el, i = 0; e && e.nodeType === 1 && i < 15; i++, e = e.parentElement || (e.getRootNode && e.getRootNode().host)) {
      const sig = `${e.tagName || ""} ${e.id || ""} ${typeof e.className === "string" ? e.className : ""} ${e.getAttribute("aria-label") || ""} ${e.getAttribute("data-testid") || ""}`;
      if (COOKIE_RX.test(sig)) return true;
      if (e.tagName === "DIALOG" || e.getAttribute("role") === "dialog" || e.getAttribute("aria-modal") === "true") {
        if (COOKIE_RX.test(textOf(e).slice(0, 400))) return true;
      }
    }
    return false;
  };

  // Which form an element belongs to (frame + form number; empty = none).
  const forms = Array.from(document.forms);
  const formKey = (el) => {
    const f = el.form || (el.closest && el.closest("form"));
    return f ? `${frameIndex}:form${Math.max(0, forms.indexOf(f))}` : "";
  };
  const GROUP_SEL = 'fieldset, [role="group"]';
  const CONTROL_SEL = 'input:not([type="hidden"]):not([type="submit"]):not([type="button"]):not([type="image"]):not([type="reset"]), select, textarea, [contenteditable=""], [contenteditable="true"], [role="combobox"], button[aria-haspopup="listbox"]';
  // Whether a container has a visible control that is not part of the field made of members.
  const hasOther = (c, members) => Array.from(c.querySelectorAll(CONTROL_SEL)).some((x) =>
    !members.some((m) => m === x || m.contains(x) || x.contains(m)) && x.getAttribute("aria-hidden") !== "true" && x.tabIndex >= 0 && shown(x));
  const before = (a, b) => !!(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING);
  const sectionOf = (el, members = [el]) => {
    if (!el) return "";
    for (let fs = el.closest && el.closest("fieldset"); fs; fs = fs.parentElement && fs.parentElement.closest("fieldset")) {
      const leg = fs.querySelector("legend");
      const lt = leg ? textOf(leg) : "";
      if (lt && lt.length <= 150 && hasOther(fs, members)) return lt; // the legend of a single field is its question
    }
    for (let c = el.parentElement; c && c !== document.body; c = c.parentElement) {
      const aria = c.getAttribute && c.getAttribute("aria-label");
      if (aria && aria.length <= 150) return aria;
      const hs = Array.from(c.querySelectorAll("h1, h2, h3, h4, h5, h6, [role='heading']")).filter((h) => !el.contains(h) && before(h, el));
      for (const h of hs.reverse()) {
        const ht = textOf(h);
        if (ht && ht.length <= 150) return ht;
      }
      const cls = (typeof c.className === "string" ? c.className : "") + " " + (c.id || "");
      if (/experience|employment|work-history|education|ausbildung|berufserfahrung/i.test(cls)) {
        return clean(c.id || c.className).slice(0, 80);
      }
    }
    return "";
  };
  const tagged = new Map();
  const stableKey = (el) => {
    const t = el.tagName || "";
    const type = (el.type || "").toLowerCase();
    const name = el.getAttribute && (el.getAttribute("name") || "");
    const htmlId = el.id || "";
    const aria = el.getAttribute && (el.getAttribute("aria-label") || el.getAttribute("aria-labelledby") || el.getAttribute("data-automation-id") || "");
    if (!name && !htmlId && !aria) return "";
    const val = type === "radio" || type === "checkbox" ? el.value || "" : "";
    let idx = 0;
    if (name) {
      const root = (el.getRootNode && el.getRootNode()) || document;
      const same = Array.from(root.querySelectorAll(t)).filter((s) => (s.getAttribute("name") || "") === name);
      idx = same.indexOf(el);
    } else if (el.parentElement) {
      const sibs = Array.from(el.parentElement.children).filter((s) => s.tagName === t);
      idx = sibs.indexOf(el);
    }
    return `${PREFIX}${t}:${type}:${name}:${val}:${htmlId}:${aria}:${idx}`;
  };
  const tag = (el) => {
    let id = el.getAttribute("data-gaj");
    if (id && id.startsWith(PREFIX) && (!tagged.has(id) || tagged.get(id) === el)) {
      tagged.set(id, el);
      return id;
    }
    const key = stableKey(el);
    const saved = key ? W.__gaj.byKey[key] : "";
    if (saved && (!tagged.has(saved) || tagged.get(saved) === el)) {
      tagged.set(saved, el);
      el.setAttribute("data-gaj", saved);
      return saved;
    }
    id = PREFIX + (++W.__gaj.n);
    tagged.set(id, el);
    if (key) W.__gaj.byKey[key] = id;
    el.setAttribute("data-gaj", id);
    return id;
  };

  // Marks of required and optional fields: a star or the word next to a star, in brackets or as the first word. A star
  // between letters is a German gender form ("Mitarbeiter*in").
  const REQ_WORD = "required|mandatory|erforderlich|pflichtfeld|pflichtangabe|obligatorisch|obligatorisk|påkrevd|pakollinen|verplicht|obligatoire|requis|obligatorio|requerido|obbligatorio|richiesto|obrigatório|wymagane|povinné|krävs|påkrævet";
  const STAR_RX = /[✱＊∗]|\*(?![\p{L}\p{N}])|(?<![\p{L}\p{N}])\*/u;
  const REQ_RX = new RegExp(`\\(\\s*(${REQ_WORD})\\s*\\)|[*✱＊∗]\\s*(${REQ_WORD})(?![\\p{L}])|^(${REQ_WORD})\\s*[.:]\\s`, "iu");
  const OPT_RX = /\(\s*(optional|freiwillig|valgfritt|valfritt|valinnainen|optionnel|facultatif|opcional|facoltativo|optioneel)\s*\)/i;
  const marks = (t) => ({ req: STAR_RX.test(t) || REQ_RX.test(t), opt: OPT_RX.test(t) });
  const unmark = (t) => clean(clean(t).replace(new RegExp(REQ_RX.source, "giu"), " ").replace(new RegExp(OPT_RX.source, "gi"), " ")
    .replace(new RegExp(STAR_RX.source, "gu"), " ")).replace(/\s+([?.,:!])/g, "$1");
  // Many forms draw the star with CSS or mark the label only by its class.
  const styledRequired = (el) => {
    if (!el) return false;
    const cls = typeof el.className === "string" ? el.className : "";
    if (/(^|[\s_-])(is-?)?required([\s_-]|$)/i.test(cls) && !/(not|non|un)-?_?required/i.test(cls)) return true;
    for (const e of [el, ...Array.from(el.querySelectorAll("*")).slice(0, 12)]) {
      for (const pseudo of ["::after", "::before"]) {
        const c = getComputedStyle(e, pseudo).content || "";
        if (/^["'].*[*✱＊∗].*["']$/.test(c) || new RegExp(`^["']\\W*(${REQ_WORD})\\W*["']$`, "i").test(c)) return true;
      }
    }
    return false;
  };

  // The elements that name a control, in the order of their weight.
  const labelEls = (el) => {
    const out = [];
    const add = (l) => { if (l && l !== el && !out.includes(l)) out.push(l); };
    const root = el.getRootNode();
    for (const id of (el.getAttribute("aria-labelledby") || "").split(/\s+/).filter(Boolean)) add(lookup(root, id));
    if (el.labels && el.labels.length) Array.from(el.labels).forEach(add);
    else if (el.id && root.querySelector) {
      try { add(root.querySelector(`label[for="${CSS.escape(el.id)}"]`)); } catch (e) {}
    }
    if (el.closest) add(el.closest("label"));
    return out;
  };
  const labelsOf = (el) => {
    const out = [];
    const add = (t) => {
      t = unmark(t);
      if (t && !out.some((o) => o.toLowerCase() === t.toLowerCase())) out.push(t);
    };
    const root = el.getRootNode();
    const lb = el.getAttribute("aria-labelledby");
    if (lb) add(lb.split(/\s+/).map((id) => lookup(root, id)).filter((l) => l && l !== el).map((l) => textOutside(l, [el])).join(" "));
    add(el.getAttribute("aria-label") || "");
    if (el.labels && el.labels.length) add(Array.from(el.labels).map((l) => textOutside(l, [el])).join(" "));
    else for (const l of labelEls(el)) if (l.tagName === "LABEL") add(textOutside(l, [el]));
    const anc = el.closest && el.closest("label");
    if (anc) add(textOutside(anc, [el]));
    return out;
  };

  // Text of a container without the controls and the given elements, so that the options of a select or the text of a
  // button never become part of the question.
  const SKIP_TEXT = "select, option, datalist, textarea, button, script, style, noscript, svg, [role='listbox'], [role='option'], [role='alert'], [role='button']";
  const textOutside = (c, skip) => {
    if (!c) return "";
    if (!c.querySelector(SKIP_TEXT) && !skip.some((x) => x !== c && c.contains(x) && textOf(x))) return textOf(c);
    const parts = [];
    const walkText = (n) => {
      for (const k of n.childNodes) {
        if (k.nodeType === 3) parts.push(k.nodeValue);
        else if (k.nodeType === 1 && !k.matches(SKIP_TEXT) && !skip.includes(k) && getComputedStyle(k).display !== "none") {
          walkText(k);
          if (getComputedStyle(k).display !== "inline") parts.push(" ");
        }
      }
    };
    walkText(c);
    return clean(parts.join(""));
  };

  // The box of a field: the smallest container that has text about it and no other control. question is the element that
  // carries the question, rest what else the box says.
  const QUESTION_SEL = "legend, label, h1, h2, h3, h4, h5, h6, [role='heading'], [class*='label' i], [class*='question' i], [class*='title' i], strong";
  const boxOf = (members, names) => {
    let c = members[0].parentElement;
    while (c && !members.every((m) => c.contains(m))) c = c.parentElement;
    for (let hops = 0; c && c !== document.body && c.tagName !== "FORM" && hops < 8; hops++, c = c.parentElement) {
      if (hasOther(c, members)) return null;
      if (names.some((n) => n === c || n.contains(c))) continue; // still inside the text of an option
      const t = textOutside(c, names);
      if (!unmark(t)) continue;
      if (t.length > 1500) return null;
      const q = Array.from(c.querySelectorAll(QUESTION_SEL)).find((e) => !names.some((n) => n === e || n.contains(e) || e.contains(n)) &&
        !members.some((m) => e.contains(m)) && !e.matches(SKIP_TEXT) && !e.closest("[role='alert']") && visible(e) && unmark(textOutside(e, names)));
      const question = unmark(q ? textOutside(q, names) : t);
      let rest = unmark(t);
      if (q) rest = clean(rest.replace(question, " "));
      return { el: c, q, question, rest: q ? rest.slice(0, 300) : "" };
    }
    return null;
  };
  const errorIn = (box) => {
    if (!box) return "";
    for (const e of box.el.querySelectorAll('[role="alert"], [class*="error" i], [class*="invalid" i]')) {
      const t = visible(e) && !e.matches(CONTROL_SEL) && !e.querySelector(CONTROL_SEL) ? textOf(e) : "";
      if (t && t.length < 220) return t;
    }
    return "";
  };

  const describedBy = (el) => {
    const ids = (el.getAttribute("aria-describedby") || "").split(/\s+/).filter(Boolean);
    const root = el.getRootNode();
    return clean(ids.map((id) => textOf(lookup(root, id))).join(" ")).slice(0, 300);
  };

  const labelOf = (el, box) => {
    const parts = labelsOf(el);
    if (!parts.length) {
      // Parts of a date share the label of the box they stand in; the empty choice says which part it is.
      for (let c = el.parentElement, hops = 0; c && hops < 5 && !parts.length; hops++, c = c.parentElement) {
        const l = c.id && document.querySelector(`label[for="${CSS.escape(c.id)}"]`);
        if (l && unmark(textOf(l))) parts.push(clean(`${unmark(textOf(l))} ${el.tagName === "SELECT" && el.options.length && el.options[0].value === "" ? el.options[0].text.replace(/[.…]+/g, "") : ""}`));
      }
    }
    if (!parts.length && box && box.question) parts.push(box.question.slice(0, 300));
    const ph = el.getAttribute("placeholder");
    if (ph && !parts.join(" ").includes(ph)) parts.push(`(placeholder: ${ph})`);
    if (!parts.length && el.name) parts.push(el.name);
    return clean(parts.join(" | ")).slice(0, 300);
  };

  // required reads every way a form marks a field: attributes, the text or style of its labels, a mark of its own in the
  // box, and the label of a group of inputs that belong together (first and last name).
  const requiredOf = (el, members, box) => {
    if ([el, ...members].some((m) => m.required || m.getAttribute("aria-required") === "true" || m.getAttribute("data-required") === "true")) return true;
    const own = members.length > 1 ? [] : labelEls(el);
    const texts = own.map(textOf);
    if (members.length <= 1) texts.push(el.getAttribute("aria-label") || "");
    if (texts.some((t) => marks(t).req)) return true;
    if (own.some(styledRequired)) return true;
    if (box) {
      const inBox = textOutside(box.el, members.length > 1 ? members.flatMap(labelEls) : []);
      if (box.q && (marks(textOf(box.q)).req || styledRequired(box.q))) return true;
      if (Array.from(box.el.querySelectorAll("span, sup, abbr, strong, em, i, b, small, div")).some((e) => !members.some((m) => e.contains(m)) && e.children.length === 0 &&
        /^[*✱＊∗]$/.test(textOf(e)) && !members.flatMap(labelEls).some((l) => members.length > 1 && l.contains(e)))) return true;
      if (REQ_RX.test(inBox) && inBox.length <= 300) return true;
      const holder = box.el.closest("[aria-required], [data-required]");
      if (holder && box.el === holder && (holder.getAttribute("aria-required") === "true" || holder.getAttribute("data-required") === "true")) return true;
    }
    const g = el.closest && el.closest('[role="group"], [role="radiogroup"], fieldset');
    if (g && !members.includes(g)) {
      if (g.getAttribute("aria-required") === "true") return true;
      const few = g.querySelectorAll(CONTROL_SEL).length <= Math.max(3, members.length);
      if (few && [g.querySelector("legend"), ...labelEls(g)].some((l) => l && marks(textOf(l)).req)) return true;
      const first = g.querySelector("label"); // a fieldset that uses a label as its legend
      if (first && !hasOther(g, members) && !members.flatMap(labelEls).includes(first) && (marks(textOf(first)).req || styledRequired(first))) return true;
    }
    return false;
  };

  // Upload fields are often just "Attach"/"Upload"; what they are for (CV, cover letter) is in the surroundings.
  const GENERIC_UPLOAD_RX = /^(\+\s*)?(uploaded?_?files?|file upload button|(hier klicken|klicken oder|dateien? (hier )?|drücken sie die eingabetaste|dokumente? reinziehen).*|drop files.*|attach( a)?( file)?|upload( a)?( file)?|datei (auswählen|hochladen|anhängen)|choose file|browse|durchsuchen|hochladen|auswählen|select (a )?file|drop (your )?files? here|dateien? hierher ziehen|anhängen)$/i;
  const UPLOAD_NOISE_RX = /(attach resume\/cv|(?<!\p{L})(attach|choose file|browse|dropbox|google drive|onedrive|enter manually|manuell eingeben|anhängen|durchsuchen|datei (auswählen|hinzufügen)|(or )?drag and drop( it| files?)? here|drop your files? or upload,?|datei(en)? ablegen oder hochladen,?|(klicken )?oder (dateien? )?hier(her)? (ablegen|hin ?ziehen|ziehen)|hier klicken, leertaste drücken oder (eine datei|dateien) hier hin ziehen, um sie hochzuladen\.?|drücken sie die eingabetaste, um das dokument hochzuladen|svgs not supported by this browser\.?)(?!\p{L}))|accepted file types?:.*$|akzeptierte dateitypen:.*$|(?<!\p{L})(\.?(pdf|docx?|rtf|odt|txt|png|jpe?g|bmp|xlsx?|html?|zip)[,\s]*){2,}(\|?\s*max\.?\s*[\d.,]+ ?mb)?|(maximal|maximum|max\.?)\s*[\d.,]+ ?mb\b[^|]*/giu;
  const fileLabel = (label) => {
    const parts = [];
    for (const p of label.split(" | ")) {
      const t = clean(p.replace(UPLOAD_NOISE_RX, " "));
      if (t.length > 1 && !parts.some((o) => o.toLowerCase() === t.toLowerCase())) parts.push(t);
    }
    return parts.join(" | ") || label;
  };
  const uploadContext = (el) => {
    let c = el.parentElement;
    for (let hops = 0; c && hops < 6; hops++, c = c.parentElement) {
      const t = textOf(c);
      if (t.length > 300) break;
      const core = clean(t.replace(UPLOAD_NOISE_RX, " ").replace(/attach|dropbox|google drive|enter manually|manuell eingeben|upload|hochladen|datei|choose file|browse|durchsuchen|accepted file types?:?[^.]*\.?|max(imum)?\.? (file )?size[^.]*\.?|\+/gi, " "));
      if (core.length >= 4) return t.slice(0, 200);
    }
    return sectionOf(el);
  };

  // The question of a group of choices: the legend or label of the group, else the text around it.
  const groupQuestion = (members, names, box) => {
    const inOption = (e) => names.some((n) => n === e || n.contains(e));
    const g = members[0].closest && members[0].closest('fieldset, [role="radiogroup"], [role="group"]');
    if (g && members.every((m) => g.contains(m)) && !hasOther(g, members)) {
      const lg = g.querySelector("legend");
      if (lg && unmark(textOf(lg))) return unmark(textOf(lg)).slice(0, 300);
      const named = labelsOf(g);
      if (named.length) return named.join(" ").slice(0, 300);
      const l = Array.from(g.querySelectorAll("label")).find((e) => !inOption(e) && !members.some((m) => e.contains(m)) && textOf(e));
      if (l) return unmark(textOf(l)).slice(0, 300);
    }
    if (box && box.question) return box.question.slice(0, 300);
    // The options do not stand alone in their box: the last label or heading in front of them.
    let c = members[0].parentElement;
    for (let hops = 0; c && c !== document.body && c.tagName !== "FORM" && hops < 10; hops++, c = c.parentElement) {
      const qs = Array.from(c.querySelectorAll(QUESTION_SEL)).filter((e) => before(e, members[0]) && !e.contains(members[0]) && !inOption(e) && !e.querySelector(CONTROL_SEL) && visible(e) && unmark(textOf(e)));
      if (qs.length) return unmark(textOf(qs[qs.length - 1])).slice(0, 300);
    }
    return "";
  };
  // Single checkboxes with a name each may still be the choices of one question ("select all that apply"). Consents that
  // only stand together stay fields of their own.
  const CONSENT_RX = /\b(agree|consent|accept|acknowledge|confirm|certify|privacy|terms|einwillig|einverstanden|datenschutz|akzeptier|stimme|zustimm|bestätig)/i;
  const choiceGroup = (el, sel) => {
    const g = el.closest && el.closest('fieldset, [role="group"]');
    if (!g) return null;
    const boxes = Array.from(g.querySelectorAll(sel));
    if (boxes.length < 2 || hasOther(g, boxes)) return null;
    const question = groupQuestion(boxes, boxes.map(optionEl).filter(Boolean), null);
    if (!question) return null;
    const own = boxes.map(optionLabel);
    if (own.some((o) => CONSENT_RX.test(o) && o.length > 25)) return null;
    return { g, boxes, question };
  };
  // The element that names one option: its own label, not the one of the question it also refers to.
  const optionEl = (m) => {
    const els = labelEls(m);
    const holder = m.closest('[role="radio"], [role="checkbox"]');
    if (holder && holder !== m) els.push(...labelEls(holder).filter((l) => !els.includes(l)));
    const g = m.closest('fieldset, [role="radiogroup"], [role="group"]');
    const asks = g ? [g.querySelector("legend"), ...labelEls(g)] : [];
    const own = els.filter((l) => !asks.includes(l) && textOf(l));
    return own.sort((a, b) => textOf(a).length - textOf(b).length)[0] || null;
  };
  const optionLabel = (m) => {
    const l = optionEl(m);
    return unmark(l ? textOutside(l, [m]) : m.getAttribute("aria-label") || "") || (m.value && m.value !== "on" ? m.value : "") || textOf(m) || m.name || "";
  };

  // react-select & co.: the input stays empty after a choice; the chosen option sits next to it as
  // "single-value" (or chips for multi-select). Without this a filled required field would count as empty.
  const CHOSEN_SEL = '[class*="single-value"], [class*="singleValue"], [class*="multi-value__label"], [class*="multiValue__label"]';
  const chosenValue = (el) => {
    let c = el.parentElement;
    for (let hops = 0; c && hops < 4; hops++, c = c.parentElement) {
      const chosen = Array.from(c.querySelectorAll(CHOSEN_SEL)).filter(visible).map(textOf).filter(Boolean);
      if (chosen.length) return chosen.join("; ").slice(0, 200);
      if (c.querySelectorAll("input, select, textarea").length > 1) break; // do not reach into a neighbour field
    }
    return "";
  };

  const PLACEHOLDER_RX = /^(|-+|select.*|choose.*|please select.*|bitte (wählen|auswählen).*|auswählen.*|wählen.*|.{0,40}\s(auswählen|wählen)\s*(\.\.\.|…)?|keine auswahl|no selection|nothing selected|nichts ausgewählt|\.\.\.)$/i;
  // Inside a CAPTCHA widget. The send button or the form itself may carry the site key of an invisible check; they are
  // none.
  const inCaptcha = (el) => {
    const box = el.closest && el.closest(".g-recaptcha, .h-captcha, .cf-turnstile, .frc-captcha, [data-sitekey]");
    return !!box && !/^(BUTTON|INPUT|FORM|BODY)$/.test(box.tagName);
  };
  // Many forms hide a real select and draw a list of their own beside it (chosen, select2, jQuery UI, Radix). Both are
  // one field: the hidden select holds the value and its choices, the drawn list the name and what it shows.
  const WIDGET_RX = /chosen|select2|selectize|ts-wrapper|nice-select|bootstrap-select|selectmenu|selectpicker|choices|selectric|custom-select/i;
  const drawnFor = new Map(); // hidden select -> its drawn list
  for (const el of all) {
    if (el.tagName !== "SELECT" || visible(el) && getComputedStyle(el).opacity !== "0") continue;
    const isList = (w) => {
      if (!w || w.tagName === "SELECT" || !visible(w)) return false;
      if (w.tagName === "LABEL" || w.querySelector("select")) return false;
      return w.matches('[role="combobox"], [aria-haspopup="listbox"]') || !!w.querySelector('[role="combobox"], [aria-haspopup="listbox"]') ||
        WIDGET_RX.test(typeof w.className === "string" ? w.className : "");
    };
    const w = [el.nextElementSibling, el.previousElementSibling, el.id && lookup(el.getRootNode(), `${el.id}_chosen`), el.id && lookup(el.getRootNode(), `${el.id}-button`)].find(isList);
    if (w) drawnFor.set(el, w);
  }
  const drawn = Array.from(drawnFor.values());
  const inDrawn = (el) => drawn.some((w) => w === el || w.contains(el));
  // A drawn checkbox or radio (Radix and others) keeps a hidden native one beside it for the browser.
  const isShadowInput = (el) => {
    if (el.getAttribute("aria-hidden") !== "true" || el.tabIndex >= 0) return false;
    const role = `[role="${el.type}"]`;
    return !!(el.previousElementSibling && el.previousElementSibling.matches(role) || el.nextElementSibling && el.nextElementSibling.matches(role));
  };

  const fields = [];
  const seenGroups = new Set();
  const TEXT_TYPES = new Set(["", "text", "email", "tel", "url", "number", "search", "date", "month", "week", "time", "datetime-local"]);
  const membersOf = {}; // elements of a field by its ID
  const push = (el, members, box, data) => {
    const id = data.id || tag(el);
    membersOf[id] = members;
    const error = errorIn(box);
    fields.push({ required: requiredOf(el, members, box), hint: describedBy(el) || (box ? box.rest : ""), name: el.getAttribute("name") || "",
      html_id: el.id || "", invalid: members.some((m) => m.getAttribute("aria-invalid") === "true") || !!error, error, ...data, id });
  };
  // A group of radios or checkboxes, native or drawn; checked tells whether one is chosen.
  const pushGroup = (kind, members, question, box, checked, id, el = members[0]) => {
    const options = members.map((m) => ({ id: tag(m), label: optionLabel(m).slice(0, 300), checked: checked(m) }));
    push(el, members, box, { id, kind, label: question, options, name: "", html_id: "",
      value: options.filter((o) => o.checked).map((o) => o.label).join("; ") });
  };
  const checkedInput = (m) => m.checked;
  const checkedAria = (m) => m.getAttribute("aria-checked") === "true";
  const textField = (el, data) => {
    const box = boxOf([el], []);
    push(el, [el], box, { label: labelOf(el, box), ...data });
  };

  for (const el of all) {
    if (inCaptcha(el) || inDrawn(el)) continue;
    const t = el.tagName;
    if (el.disabled) continue;
    if ((t === "INPUT" || t === "SELECT") && inCookieBanner(el)) continue; // the purposes of a cookie banner
    if (t === "INPUT") {
      const type = (el.getAttribute("type") || "").toLowerCase();
      if (["hidden", "submit", "button", "image", "reset"].includes(type)) continue;
      if (type === "file") {
        if (inHiddenSection(el)) continue;
        const box = boxOf([el], []);
        // The group around the buttons names the file; the input itself is often only "Attach".
        const g = el.closest('[role="group"], fieldset');
        const named = g && g.querySelectorAll('input[type="file"]').length === 1 && !hasOther(g, [el]) ? labelsOf(g).join(" ") : "";
        let label = named || labelOf(el, box);
        if (!label || GENERIC_UPLOAD_RX.test(label.split(" | ")[0].trim())) label = unmark(uploadContext(el)) || label;
        push(el, [el], box, { kind: "file", label: fileLabel(label), accept: el.accept || "", multiple: !!el.multiple,
          value: el.files && el.files.length ? Array.from(el.files).map((f) => f.name).join(", ") : "" });
        continue;
      }
      if (type === "radio" || type === "checkbox") {
        if (!shown(el) || isShadowInput(el)) continue;
        const name = el.name;
        const root = el.getRootNode();
        let members = name && root.querySelectorAll
          ? Array.from(root.querySelectorAll(`input[type="${type}"][name="${CSS.escape(name)}"]`)).filter((m) => m.form === el.form && !m.disabled)
          : [el];
        // Some forms name every checkbox after its text, so equal answers of two questions share a name.
        if (type === "checkbox") members = members.filter((m) => m.closest(GROUP_SEL) === el.closest(GROUP_SEL));
        let group = null;
        if (type === "checkbox" && members.length <= 1) {
          group = choiceGroup(el, 'input[type="checkbox"]');
          members = group ? group.boxes : [el];
        }
        if (type === "checkbox" && !group && members.length <= 1) {
          let box = boxOf([el], []);
          let label = labelOf(el, box);
          // "Yes" or "I agree" says nothing without the text it stands under
          if (label.split(/\s+/).length <= 4) {
            const own = [optionEl(el)].filter(Boolean);
            const around = boxOf([el], own);
            const question = groupQuestion([el], own, around);
            if (question && question !== label && !question.includes(label) && !label.includes(question)) [box, label] = [around || box, clean(`${question} | ${label}`).slice(0, 300)];
          }
          push(el, [el], box, { kind: "checkbox", label, value: el.checked ? "checked" : "" });
          continue;
        }
        if (seenGroups.has(members[0])) continue;
        seenGroups.add(members[0]);
        const names = members.map(optionEl).filter(Boolean);
        const box = boxOf(members, names);
        pushGroup(type === "radio" ? "radio" : "checkbox_group", members, group ? group.question : groupQuestion(members, names, box), box, checkedInput);
        continue;
      }
      if (type !== "range" && (!visible(el) || ariaHidden(el) || shimInput(el)) || type === "range" && !visible(el.parentElement)) continue;
      if (type === "password") {
        push(el, [el], null, { kind: "password", label: labelOf(el, boxOf([el], [])), value: "" });
        continue;
      }
      if (type === "range") {
        // A slider with few steps is a list of numbers; until it is moved it has no answer.
        const [lo, hi, step] = [parseFloat(el.min || "0"), parseFloat(el.max || "100"), parseFloat(el.step || "1") || 1];
        if (!(hi > lo) || (hi - lo) / step > 100) continue;
        const options = [];
        for (let v = lo; v <= hi; v += step) options.push({ label: String(v), value: String(v) });
        textField(el, { kind: "select", input_type: "range", options, value: el.getAttribute("data-gaj-set") ? el.value : "" });
        continue;
      }
      if (!TEXT_TYPES.has(type)) continue;
      const role = el.getAttribute("role");
      const combo = role === "combobox" || el.getAttribute("aria-autocomplete") === "list" || !!el.getAttribute("aria-controls") && el.getAttribute("aria-expanded") !== null;
      textField(el, { kind: combo ? "combobox" : (type === "date" ? "date" : "text"), input_type: type || "text", value: el.value || (combo ? chosenValue(el) : ""),
        autocomplete: el.getAttribute("autocomplete") || "", max_length: el.maxLength > 0 ? el.maxLength : 0 });
    } else if (t === "TEXTAREA") {
      if (!visible(el) || ariaHidden(el) || shimInput(el)) continue;
      textField(el, { kind: "textarea", value: el.value || "", max_length: el.maxLength > 0 ? el.maxLength : 0 });
    } else if (t === "SELECT") {
      const list = drawnFor.get(el);
      if (!list && !visible(el) && !(el.parentElement && visible(el.parentElement))) continue;
      const options = Array.from(el.options).slice(0, 250).map((o) => ({ label: clean(o.text), value: o.value })).filter((o) => o.value !== "" || !PLACEHOLDER_RX.test(o.label) && !/(\.\.\.|…)$/.test(o.label));
      const chosen = Array.from(el.selectedOptions).filter((o) => o.value !== "" && !PLACEHOLDER_RX.test(clean(o.text)));
      const data = { kind: "select", multiple: !!el.multiple, options, value: chosen.map((o) => clean(o.text)).join("; ") };
      if (list) {
        const shows = list.matches('[role="combobox"]') ? list : list.querySelector('[role="combobox"]') || list;
        const names = labelsOf(shows);
        // Until it is set the drawn list says whether something is chosen: the select itself always has a first choice.
        const text = textOf(shows);
        if (!el.hasAttribute("data-gaj-set") && (shows.hasAttribute("data-placeholder") || PLACEHOLDER_RX.test(text))) data.value = "";
        const box = boxOf([el, list], []);
        if (!labelsOf(el).length && names.length) data.label = names.join(" | ").slice(0, 300);
        else data.label = labelOf(el, box);
        push(el, [el], box, { ...data, required: requiredOf(el, [el], box) || shows.getAttribute("aria-required") === "true" || names.length > 0 && labelEls(shows).some((l) => marks(textOf(l)).req || styledRequired(l)),
          invalid: el.getAttribute("aria-invalid") === "true" || shows.getAttribute("aria-invalid") === "true" });
        continue;
      }
      textField(el, data);
    } else if (el.isContentEditable && el.getAttribute("contenteditable") !== null && !(el.parentElement && el.parentElement.isContentEditable)) {
      if (visible(el)) textField(el, { kind: "richtext", value: textOf(el).slice(0, 500) });
    } else {
      const role = el.getAttribute && el.getAttribute("role");
      // Workday: selects are <button aria-haspopup="listbox"> without any role attribute
      // Teamtailor: a dropdown is a button that opens a menu of radio or checkbox items
      const menu = t === "BUTTON" && el.getAttribute("aria-controls") && visible(el) ? lookup(el.getRootNode(), el.getAttribute("aria-controls")) : null;
      const items = menu ? Array.from(menu.querySelectorAll('[role="menuitemradio"], [role="menuitemcheckbox"]')) : [];
      if (items.length) {
        const box = boxOf(items, items);
        const multi = items.some((m) => m.getAttribute("role") === "menuitemcheckbox");
        pushGroup(multi ? "checkbox_group" : "radio", items, groupQuestion(items, items, box) || labelOf(el, box), box, checkedAria, tag(el), el);
        continue;
      }
      const listButton = !!el.getAttribute && el.getAttribute("aria-haspopup") === "listbox" && (role === "button" || t === "BUTTON");
      if ((!role && !listButton) || !visible(el)) continue;
      if ((role === "combobox" || listButton) && t !== "INPUT") {
        const text = textOf(el).slice(0, 120);
        // The name of the button often contains its value ("State Berlin Required"); the label beside it does not.
        const names = labelsOf(el);
        const label = names.filter((n) => !names.some((o) => o !== n && n.toLowerCase().startsWith(o.toLowerCase()))).join(" | ");
        textField(el, { kind: "combobox", ...(label ? { label } : {}), value: PLACEHOLDER_RX.test(text) ? "" : text });
      } else if ((role === "radio" || role === "checkbox" || role === "switch") && !el.querySelector("input")) {
        const g = el.closest('[role="radiogroup"], fieldset, [role="group"]');
        const members = g ? Array.from(g.querySelectorAll(`[role="${role}"]`)).filter(visible) : [el];
        const group = role === "checkbox" ? choiceGroup(el, '[role="checkbox"]') : null;
        const question = role === "radio" && members.length > 1 ? groupQuestion(members, members, boxOf(members, members)) : group ? group.question : "";
        if (question) {
          if (seenGroups.has(members[0])) continue;
          seenGroups.add(members[0]);
          pushGroup(role === "radio" ? "radio" : "checkbox_group", members, question, boxOf(members, members), checkedAria);
          continue;
        }
        // An ARIA radio or checkbox is named by its own label or text; the context would merge its neighbours.
        const own = el.getAttribute("aria-label") || (el.getAttribute("aria-labelledby") ? labelsOf(el).join(" | ") : "") || textOf(el);
        const box = boxOf([el], []);
        push(el, [el], box, { kind: role === "radio" ? "aria_radio" : "aria_checkbox", label: unmark(own).slice(0, 300) || labelOf(el, box),
          required: requiredOf(el, [el], box) || marks(own).req, value: checkedAria(el) ? "checked" : "" });
      } else if (role === "group" || role === "radiogroup") {
        const btns = Array.from(el.querySelectorAll("button[aria-pressed]")).filter(visible);
        if (btns.length < 2) continue;
        const box = boxOf(btns, btns);
        const options = btns.map((b) => ({ id: tag(b), label: textOf(b), checked: b.getAttribute("aria-pressed") === "true" }));
        push(el, btns, box, { kind: "radio", label: labelsOf(el).join(" ") || groupQuestion(btns, btns, box), options,
          value: options.filter((o) => o.checked).map((o) => o.label).join("; ") });
      }
    }
  }

  // Buttons and links that drive the flow ("open external page" leads to the employer's form).
  const ACTION_RX = /apply|bewerb|bewirb|formular|sollicit|postul|candidat|solicit|inscri|ansök|ansøg|søk|aplik|absend|abschick|einreich|schritt|konto|account|anmeld|registr|sign ?(in|up)|log ?in|extern|stellenanzeige|original|unternehmens|submit|absenden|senden|send|weiter|next|continue|fortfahren|review|überprüf|ueberpruef|start|jetzt|interessiert|interested|intéress|upload|hochladen|lebenslauf|resume|cv|manuell|manually|accept|akzeptier|zustimm|agree|allow|ablehn|reject|decline|deny|notwendig|erforderlich|essenziell|necessary|essential|alle|cookie|ok\b|got it|verstanden|schließen|close|autofill|ausfüllen/i;
  const AUTOFILL_RX = /(apply|bewerben|bewirb dich|solliciteren|postuler|continue|weiter|fortfahren|sign ?(in|up)|log ?in|anmelden|einloggen|registrieren|start) (with|via|mit|met|avec|über|using) (linkedin|xing|indeed|google|seek|stepstone|facebook|apple|microsoft|github|whatsapp)|mit (linkedin|xing|indeed|google|whatsapp|facebook|.{2,40}profil) (bewerben|anmelden|fortfahren)|mit .{2,40}profil bewerben|easy apply|auto-?fill|automatisch ausfüllen|(aus|mit) (dem |meinem )?lebenslauf (ausfüllen|befüllen|übernehmen|bewerben)|lebenslauf (importieren|hochladen und ausfüllen)|import (from )?(your )?(resume|cv)|(resume|cv) (import|parsing|autofill)|fill (out )?(the form )?(from|with) (your )?(resume|cv)|apply with (your )?(resume|cv)|mit lebenslauf bewerben|quick ?apply/i;
  const found = [];
  for (const el of all) {
    if (inCaptcha(el)) continue;
    const t = el.tagName;
    const role = el.getAttribute && el.getAttribute("role");
    const isBtn = t === "BUTTON" || (t === "INPUT" && /^(submit|button)$/i.test(el.type)) || role === "button" || role === "tab" || role === "link" || t === "A";
    if (!isBtn || !visible(el) || inDrawn(el)) continue;
    if (el.getAttribute("aria-haspopup") === "listbox" && (role === "button" || t === "BUTTON")) continue; // a select
    // A link to the form counts even when its text was left empty.
    const toForm = t === "A" && /\/apply\/?([?#].*)?$/i.test(el.getAttribute("href") || "");
    const text = clean(textOf(el) || el.value || el.getAttribute("aria-label") || el.title || (toForm ? "Apply" : "")).slice(0, 120);
    if (!text) continue;
    if (t === "A" && !ACTION_RX.test(text)) continue;
    const isNativePortalApply = (/(linkedin|indeed)\.[a-z.]+$/i.test(window.location.hostname)) && /(easy apply|einfach bewerben|indeed bewerbung|apply now|jetzt bewerben)/i.test(text);
    const isAutofill = !isNativePortalApply && AUTOFILL_RX.test(text);
    const COOKIE_TEXT_RX = /\b(all\s+cookies|alle\s+cookies|cookies?\s+(ablehnen|reject|decline|akzeptieren|accept)|cookie[-\s]?(einstellungen|settings|preferences)|nur\s+(notwendige|erforderliche|essenzielle)\s+cookies|only\s+(necessary|essential|required)\s+cookies)\b/i;
    // A link that goes nowhere runs a script: it is a button.
    const target = t === "A" ? (el.getAttribute("href") || "").trim() : "";
    const link = t === "A" && target !== "" && !/^(#!?$|javascript:)/i.test(target);
    const btn = { id: tag(el), text, kind: link ? "link" : (el.type === "submit" || /submit/i.test(el.getAttribute("type") || "") ? "submit" : "button"),
      href: link ? (el.href || "").slice(0, 2000) : "", disabled: !!el.disabled || el.getAttribute("aria-disabled") === "true",
      form: formKey(el), section: sectionOf(el), autofill: isAutofill, cookie: inCookieBanner(el) || COOKIE_TEXT_RX.test(text),
      // toggle buttons (Ashby yes/no): pressed = chosen; another click would clear the choice
      pressed: el.getAttribute("aria-pressed") === "true" };
    // Important ones first: form buttons, autofill, cookie consent, flow buttons; navigation last.
    btn._rank = (btn.form ? 0 : 2) + (btn.autofill ? -2 : 0) + (ACTION_RX.test(text) ? 0 : 1) + (btn.cookie ? -1 : 0);
    found.push(btn);
    if (found.length >= 400) break;
  }
  const buttons = found.map((b, i) => [b, i]).sort((a, b) => a[0]._rank - b[0]._rank || a[1] - b[1]).slice(0, 80)
    .sort((a, b) => a[1] - b[1]).map(([b]) => { delete b._rank; return b; });

  // Error messages
  const errors = [];
  for (const el of all) {
    const cls = typeof el.className === "string" ? el.className : "";
    const role = el.getAttribute && el.getAttribute("role");
    if (role === "alert" || /(^|[\s_-])(error|invalid|danger)([\s_-]|$)/i.test(cls) || el.getAttribute("aria-live") === "assertive") {
      if (!visible(el)) continue;
      const t = textOf(el);
      if (t && t.length < 220 && !errors.includes(t)) errors.push(t);
      if (errors.length >= 20) break;
    }
  }

  // CAPTCHA signals
  const captchaToken = all.some(
    (t) => t.matches && t.matches('[name="g-recaptcha-response"], [name="h-captcha-response"], [name="cf-turnstile-response"], [name="frc-captcha-solution"]') &&
      typeof t.value === "string" && t.value.trim().length > 0
  );
  const captcha = [];
  for (const el of all) {
    const src = (el.tagName === "IFRAME" ? el.src || "" : "").toLowerCase();
    const cls = typeof el.className === "string" ? el.className : "";
    const hit = /recaptcha|hcaptcha|turnstile|challenges\.cloudflare|captcha/.test(src) ||
      /g-recaptcha|h-captcha|cf-turnstile|frc-captcha/.test(cls) || (el.getAttribute && el.getAttribute("data-sitekey"));
    if (!hit) continue;
    const r = el.getBoundingClientRect();
    if (/size=invisible/.test(src) || (el.getAttribute && el.getAttribute("data-size") === "invisible")) continue;
    // A widget is a frame or the box around it. The form's own button can carry the site key of an invisible check,
    // and a challenge waits hidden or far off the page until it is needed.
    const box = el.tagName === "IFRAME" || el.tagName === "DIV" || el.tagName === "SPAN" || el.tagName.includes("-");
    const onPage = r.bottom + scrollY > 0 && r.right + scrollX > 0;
    const challenge = /bframe|challenge|api2\/anchor|hcaptcha|turnstile/.test(src) || /h-captcha|cf-turnstile|g-recaptcha/.test(cls);
    captcha.push({ src: src.slice(0, 120), cls: cls.slice(0, 60), visible: box && onPage && visible(el) && r.width > 40 && r.height > 40, challenge });
  }

  for (const f of fields) {
    const members = membersOf[f.id];
    f.form = formKey(members[0]);
    f.section = sectionOf(members[0], members);
  }

  const headings = Array.from(document.querySelectorAll("h1,h2,h3")).filter(visible).map(textOf).filter(Boolean).slice(0, 15);
  return {
    url: location.href,
    title: document.title,
    fields,
    buttons,
    errors,
    captcha,
    captcha_token: captchaToken,
    headings,
    text: (document.body ? document.body.innerText : "").slice(0, frameIndex === 0 ? 6000 : 1500),
  };
}
,
focus: (id) => {
  const el = ((id) => {
  const walk = (root) => {
    const hit = root.querySelector('[data-gaj="' + CSS.escape(id) + '"]');
    if (hit) return hit;
    for (const el of root.querySelectorAll("*")) {
      if (el.shadowRoot) { const f = walk(el.shadowRoot); if (f) return f; }
    }
    return null;
  };
  return walk(document);
})(id);
  if (!el) return false;
  el.focus();
  if (typeof el.select === "function") el.select();
  else if (el.isContentEditable) {
    const r = document.createRange(); r.selectNodeContents(el);
    const sel = getSelection(); sel.removeAllRanges(); sel.addRange(r);
  }
  return document.activeElement === el || el.contains(document.activeElement) ||
    (el.getRootNode().activeElement === el);
},
give: (arg) => {
  const el = ((id) => {
  const walk = (root) => {
    const hit = root.querySelector('[data-gaj="' + CSS.escape(id) + '"]');
    if (hit) return hit;
    for (const el of root.querySelectorAll("*")) {
      if (el.shadowRoot) { const f = walk(el.shadowRoot); if (f) return f; }
    }
    return null;
  };
  return walk(document);
})(arg.id);
  if (!el || el.tagName !== "INPUT" || el.type !== "file") return null;
  if (arg.files.length > 1 && !el.multiple) return null;
  const all = new DataTransfer();
  for (const f of arg.files) {
    all.items.add(new File([Uint8Array.from(atob(f.data), (c) => c.charCodeAt(0))], f.name, { type: f.type }));
  }
  el.files = all.files;
  const names = Array.from(el.files, (f) => f.name);
  el.dispatchEvent(new Event("input", { bubbles: true }));
  el.dispatchEvent(new Event("change", { bubbles: true }));
  return names;
},
gone: (id) => {
  const el = ((id) => {
  const walk = (root) => {
    const hit = root.querySelector('[data-gaj="' + CSS.escape(id) + '"]');
    if (hit) return hit;
    for (const el of root.querySelectorAll("*")) {
      if (el.shadowRoot) { const f = walk(el.shadowRoot); if (f) return f; }
    }
    return null;
  };
  return walk(document);
})(id);
  if (!el || !el.isConnected) return true;
  const r = el.getBoundingClientRect();
  if (r.width < 1 || r.height < 1 || getComputedStyle(el).visibility === "hidden") return true;
  for (let e = el; e && e.nodeType === 1; e = e.parentElement) if (parseFloat(getComputedStyle(e).opacity) < 0.05) return true;
  return false;
},
leave: (id) => {
  const el = ((id) => {
  const walk = (root) => {
    const hit = root.querySelector('[data-gaj="' + CSS.escape(id) + '"]');
    if (hit) return hit;
    for (const el of root.querySelectorAll("*")) {
      if (el.shadowRoot) { const f = walk(el.shadowRoot); if (f) return f; }
    }
    return null;
  };
  return walk(document);
})(id);
  if (!el) return false;
  if (el.tagName === "INPUT" && (el.getAttribute("role") === "combobox" || el.getAttribute("aria-autocomplete")) && el.value) {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(el, "");
    el.dispatchEvent(new Event("input", { bubbles: true }));
  }
  (() => {
  const el = document.activeElement;
  if (!el || !el.blur || el === document.body) return;
  el.blur();
  if (!document.hasFocus()) {
    el.dispatchEvent(new FocusEvent("blur"));
    el.dispatchEvent(new FocusEvent("focusout", { bubbles: true, composed: true }));
  }
})();
  return el.getAttribute("aria-expanded") === "true" && el.tagName !== "INPUT";
},
options: (prefix) => {
  const shown = (e) => { const r = e.getBoundingClientRect(); const cs = getComputedStyle(e);
    return r.width >= 1 && r.height >= 1 && cs.visibility !== "hidden" && cs.display !== "none"; };
  const out = [];
  let n = 0;
  for (const el of document.querySelectorAll('[role="option"]')) {
    if (!shown(el) || el.getAttribute("aria-disabled") === "true") continue;
    const id = prefix + "o" + (++n);
    el.setAttribute("data-gaj", id);
    out.push({ id, label: (el.innerText || el.textContent || "").replace(/\s+/g, " ").trim().slice(0, 200) });
    if (out.length >= 300) break;
  }
  return out;
},
point: (id) => {
  const el = ((id) => {
  const walk = (root) => {
    const hit = root.querySelector('[data-gaj="' + CSS.escape(id) + '"]');
    if (hit) return hit;
    for (const el of root.querySelectorAll("*")) {
      if (el.shadowRoot) { const f = walk(el.shadowRoot); if (f) return f; }
    }
    return null;
  };
  return walk(document);
})(id);
  if (!el) return null;
  const drawn = (e) => { if (!e) return false; const r = e.getBoundingClientRect(); return r.width >= 1 && r.height >= 1 && getComputedStyle(e).visibility !== "hidden"; };
  let t = el;
  if (!drawn(el)) {
    const root = el.getRootNode();
    const named = (el.getAttribute("aria-labelledby") || "").split(/\s+/).filter(Boolean).map((i) => root.getElementById ? root.getElementById(i) : null);
    t = [el.closest('[role="checkbox"], [role="radio"]'), ...(el.labels || []), ...named, el.closest("label")].find(drawn) || el;
  }
  t.scrollIntoView({ block: "center", inline: "center" });
  const r = t.getBoundingClientRect();
  let x = r.left + r.width / 2, y = r.top + r.height / 2;
  if (!t.closest("a, button") && t.querySelector("a[href]")) {
    const free = [[8, 8], [8, r.height / 2], [r.width / 2, r.height / 2], [r.width - 8, r.height / 2], [r.width / 4, r.height / 2]]
      .find(([dx, dy]) => { const at = document.elementFromPoint(r.left + dx, r.top + dy); return at && t.contains(at) && !at.closest("a"); });
    if (free) { x = r.left + free[0]; y = r.top + free[1]; }
  }
  return { x, y, w: r.width, h: r.height };
},
press: (id) => {
  const el = ((id) => {
  const walk = (root) => {
    const hit = root.querySelector('[data-gaj="' + CSS.escape(id) + '"]');
    if (hit) return hit;
    for (const el of root.querySelectorAll("*")) {
      if (el.shadowRoot) { const f = walk(el.shadowRoot); if (f) return f; }
    }
    return null;
  };
  return walk(document);
})(id), at = ((id) => {
  const el = ((id) => {
  const walk = (root) => {
    const hit = root.querySelector('[data-gaj="' + CSS.escape(id) + '"]');
    if (hit) return hit;
    for (const el of root.querySelectorAll("*")) {
      if (el.shadowRoot) { const f = walk(el.shadowRoot); if (f) return f; }
    }
    return null;
  };
  return walk(document);
})(id);
  if (!el) return null;
  const drawn = (e) => { if (!e) return false; const r = e.getBoundingClientRect(); return r.width >= 1 && r.height >= 1 && getComputedStyle(e).visibility !== "hidden"; };
  let t = el;
  if (!drawn(el)) {
    const root = el.getRootNode();
    const named = (el.getAttribute("aria-labelledby") || "").split(/\s+/).filter(Boolean).map((i) => root.getElementById ? root.getElementById(i) : null);
    t = [el.closest('[role="checkbox"], [role="radio"]'), ...(el.labels || []), ...named, el.closest("label")].find(drawn) || el;
  }
  t.scrollIntoView({ block: "center", inline: "center" });
  const r = t.getBoundingClientRect();
  let x = r.left + r.width / 2, y = r.top + r.height / 2;
  if (!t.closest("a, button") && t.querySelector("a[href]")) {
    const free = [[8, 8], [8, r.height / 2], [r.width / 2, r.height / 2], [r.width - 8, r.height / 2], [r.width / 4, r.height / 2]]
      .find(([dx, dy]) => { const at = document.elementFromPoint(r.left + dx, r.top + dy); return at && t.contains(at) && !at.closest("a"); });
    if (free) { x = r.left + free[0]; y = r.top + free[1]; }
  }
  return { x, y, w: r.width, h: r.height };
})(id);
  if (!el || !at) return false;
  let hit = document.elementFromPoint(at.x, at.y);
  while (hit && hit.shadowRoot && hit.shadowRoot.elementFromPoint(at.x, at.y) && hit.shadowRoot.elementFromPoint(at.x, at.y) !== hit) hit = hit.shadowRoot.elementFromPoint(at.x, at.y);
  if (!hit) hit = el;
  const opt = { bubbles: true, cancelable: true, composed: true, view: window, clientX: at.x, clientY: at.y, button: 0 };
  hit.dispatchEvent(new PointerEvent("pointerdown", { ...opt, buttons: 1, isPrimary: true, pointerType: "mouse" }));
  const go = hit.dispatchEvent(new MouseEvent("mousedown", { ...opt, buttons: 1 }));
  const taker = hit.closest("input, textarea, select, button, a[href], [tabindex], [contenteditable]");
  if (go && taker && document.activeElement !== taker) { taker.focus({ preventScroll: true }); ((el) => {
  if (document.hasFocus()) return;
  el.dispatchEvent(new FocusEvent("focus"));
  el.dispatchEvent(new FocusEvent("focusin", { bubbles: true, composed: true }));
})(taker); }
  else if (!go && document.activeElement && document.activeElement !== document.body) ((el) => {
  if (document.hasFocus()) return;
  el.dispatchEvent(new FocusEvent("focus"));
  el.dispatchEvent(new FocusEvent("focusin", { bubbles: true, composed: true }));
})(document.activeElement);
  hit.dispatchEvent(new PointerEvent("pointerup", { ...opt, isPrimary: true, pointerType: "mouse" }));
  hit.dispatchEvent(new MouseEvent("mouseup", opt));
  if (typeof hit.click === "function") hit.click();
  else hit.dispatchEvent(new MouseEvent("click", opt));
  return true;
},
probe: () => {
  if (!window.__gajProbe) {
    const s = { dom: 0, input: 0, scroll: 0, pointer: 0, invalid: [] };
    new MutationObserver((rs) => { s.dom += rs.length; })
      .observe(document, { subtree: true, childList: true, attributes: true, characterData: true });
    addEventListener("pointerdown", () => { s.pointer++; }, true);
    addEventListener("input", () => { s.input++; }, true);
    addEventListener("change", () => { s.input++; }, true);
    addEventListener("scroll", () => { s.scroll++; }, true);
    addEventListener("invalid", (e) => {
      s.invalid.push(e.target.getAttribute("data-gaj") || e.target.name || "");
    }, true);
    window.__gajProbe = s;
  }
  const s = window.__gajProbe;
  return { dom: s.dom, input: s.input, scroll: s.scroll, pointer: s.pointer, invalid: s.invalid.slice(),
    href: location.href, origin: performance.timeOrigin,
    res: performance.getEntriesByType("resource").length };
},
scroll: () => { window.scrollTo(0, document.documentElement.scrollHeight); return true; },
set: (arg) => {
  const el = ((id) => {
  const walk = (root) => {
    const hit = root.querySelector('[data-gaj="' + CSS.escape(id) + '"]');
    if (hit) return hit;
    for (const el of root.querySelectorAll("*")) {
      if (el.shadowRoot) { const f = walk(el.shadowRoot); if (f) return f; }
    }
    return null;
  };
  return walk(document);
})(arg.id);
  if (!el) return false;
  const proto = el.tagName === "SELECT" ? HTMLSelectElement.prototype
    : el.tagName === "TEXTAREA" ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
  Object.getOwnPropertyDescriptor(proto, "value").set.call(el, arg.value);
  el.setAttribute("data-gaj-set", "1");
  el.dispatchEvent(new Event("input", { bubbles: true }));
  el.dispatchEvent(new Event("change", { bubbles: true }));
  return true;
},
type: (arg) => {
  const el = ((id) => {
  const walk = (root) => {
    const hit = root.querySelector('[data-gaj="' + CSS.escape(id) + '"]');
    if (hit) return hit;
    for (const el of root.querySelectorAll("*")) {
      if (el.shadowRoot) { const f = walk(el.shadowRoot); if (f) return f; }
    }
    return null;
  };
  return walk(document);
})(arg.id);
  if (!el) return false;
  ((id) => {
  const el = ((id) => {
  const walk = (root) => {
    const hit = root.querySelector('[data-gaj="' + CSS.escape(id) + '"]');
    if (hit) return hit;
    for (const el of root.querySelectorAll("*")) {
      if (el.shadowRoot) { const f = walk(el.shadowRoot); if (f) return f; }
    }
    return null;
  };
  return walk(document);
})(id);
  if (!el) return false;
  el.focus();
  if (typeof el.select === "function") el.select();
  else if (el.isContentEditable) {
    const r = document.createRange(); r.selectNodeContents(el);
    const sel = getSelection(); sel.removeAllRanges(); sel.addRange(r);
  }
  return document.activeElement === el || el.contains(document.activeElement) ||
    (el.getRootNode().activeElement === el);
})(arg.id);
  ((el) => {
  if (document.hasFocus()) return;
  el.dispatchEvent(new FocusEvent("focus"));
  el.dispatchEvent(new FocusEvent("focusin", { bubbles: true, composed: true }));
})(el);
  if (el.isContentEditable) {
    if (!document.execCommand("insertText", false, arg.value)) {
      el.textContent = arg.value;
      el.dispatchEvent(new InputEvent("input", { bubbles: true, inputType: "insertText", data: arg.value }));
    }
    return true;
  }
  return ((arg) => {
  const el = ((id) => {
  const walk = (root) => {
    const hit = root.querySelector('[data-gaj="' + CSS.escape(id) + '"]');
    if (hit) return hit;
    for (const el of root.querySelectorAll("*")) {
      if (el.shadowRoot) { const f = walk(el.shadowRoot); if (f) return f; }
    }
    return null;
  };
  return walk(document);
})(arg.id);
  if (!el) return false;
  const proto = el.tagName === "SELECT" ? HTMLSelectElement.prototype
    : el.tagName === "TEXTAREA" ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
  Object.getOwnPropertyDescriptor(proto, "value").set.call(el, arg.value);
  el.setAttribute("data-gaj-set", "1");
  el.dispatchEvent(new Event("input", { bubbles: true }));
  el.dispatchEvent(new Event("change", { bubbles: true }));
  return true;
})(arg);
},
};
