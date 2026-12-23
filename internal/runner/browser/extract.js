// Runs in every frame. Finds all operable form elements (also inside open shadow roots), gives them stable IDs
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
  const visible = (el) => {
    if (!el || !el.isConnected || styleHidden(el)) return false;
    const r = el.getBoundingClientRect();
    return r.width > 2 && r.height > 2;
  };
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
  const COOKIE_RX = /cookie|consent|gdpr|dsgvo|onetrust|usercentrics|didomi|cookiebot|sp_message|truste|borlabs|klaro|iubenda|cmp-|cmp_|\bcmp\b|cc-banner|cookiefirst|axeptio/i;
  const inCookieBanner = (el) => {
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
  const sectionOf = (el) => {
    if (!el) return "";
    const fs = el.closest && el.closest("fieldset");
    if (fs) {
      const leg = fs.querySelector("legend");
      if (leg) {
        const lt = textOf(leg);
        if (lt && lt.length <= 150) return lt;
      }
    }
    for (let c = el.parentElement; c && c !== document.body; c = c.parentElement) {
      const aria = c.getAttribute && c.getAttribute("aria-label");
      if (aria && aria.length <= 150) return aria;
      const h = c.querySelector && c.querySelector("h1, h2, h3, h4, h5, h6, [role='heading']");
      if (h && c.contains(h) && !el.contains(h)) {
        const ht = textOf(h);
        if (ht && ht.length <= 150) {
          const inputs = c.querySelectorAll("input, select, textarea");
          if (inputs.length <= 30) return ht;
        }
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

  const lookup = (root, id) => {
    try {
      return (root.getElementById && root.getElementById(id)) || document.getElementById(id);
    } catch (e) {
      return null;
    }
  };

  const labelsOf = (el) => {
    const out = [];
    const root = el.getRootNode();
    const lb = el.getAttribute("aria-labelledby");
    if (lb) out.push(lb.split(/\s+/).map((id) => textOf(lookup(root, id))).join(" "));
    const al = el.getAttribute("aria-label");
    if (al) out.push(al);
    if (el.labels && el.labels.length) out.push(Array.from(el.labels).map(textOf).join(" "));
    else if (el.id && root.querySelector) {
      try {
        const l = root.querySelector(`label[for="${CSS.escape(el.id)}"]`);
        if (l) out.push(textOf(l));
      } catch (e) {}
    }
    const anc = el.closest && el.closest("label");
    if (anc && !out.includes(textOf(anc))) out.push(textOf(anc));
    return out.filter(Boolean);
  };

  const contextLabel = (el) => {
    // Text of the nearest small container (e.g. <div><span>First name</span><input></div>)
    let c = el.parentElement;
    for (let hops = 0; c && hops < 5; hops++, c = c.parentElement) {
      const t = textOf(c);
      if (t && t.length <= 240) return t;
      if (t && t.length > 240) {
        // look at preceding siblings
        let p = el.previousElementSibling || (el.parentElement && el.parentElement.previousElementSibling);
        for (let i = 0; p && i < 3; i++, p = p.previousElementSibling) {
          const pt = textOf(p);
          if (pt && pt.length <= 200) return pt;
        }
        return "";
      }
    }
    return "";
  };

  const describedBy = (el) => {
    const ids = (el.getAttribute("aria-describedby") || "").split(/\s+/).filter(Boolean);
    const root = el.getRootNode();
    return clean(ids.map((id) => textOf(lookup(root, id))).join(" ")).slice(0, 300);
  };

  const labelOf = (el) => {
    const parts = labelsOf(el);
    if (!parts.length) {
      const ctx = contextLabel(el);
      if (ctx) parts.push(ctx);
    }
    const ph = el.getAttribute("placeholder");
    if (ph && !parts.join(" ").includes(ph)) parts.push(`(placeholder: ${ph})`);
    if (!parts.length && el.name) parts.push(el.name);
    return clean(parts.join(" | ")).slice(0, 300);
  };

  // Upload fields are often just "Attach"/"Upload"; what they are for (CV, cover letter) is in the surroundings.
  const GENERIC_UPLOAD_RX = /^(\+\s*)?(attach( a)?( file)?|upload( a)?( file)?|datei (auswählen|hochladen|anhängen)|choose file|browse|durchsuchen|hochladen|auswählen|select (a )?file|drop (your )?files? here|dateien? hierher ziehen|anhängen)$/i;
  const uploadContext = (el) => {
    let c = el.parentElement;
    for (let hops = 0; c && hops < 6; hops++, c = c.parentElement) {
      const t = textOf(c);
      if (t.length > 300) break;
      const core = clean(t.replace(/attach|dropbox|google drive|enter manually|manuell eingeben|upload|hochladen|datei|choose file|browse|durchsuchen|accepted file types?:?[^.]*\.?|max(imum)?\.? (file )?size[^.]*\.?|\+/gi, " "));
      if (core.length >= 4) return t.slice(0, 200);
    }
    return "";
  };

  const isRequired = (el, label) =>
    !!(el.required || el.getAttribute("aria-required") === "true" || /\*\s*$|\*\s*\||\(required\)|pflicht/i.test(label));

  const groupQuestion = (members, optionLabels) => {
    const fs = members[0].closest && members[0].closest("fieldset");
    if (fs) {
      const lg = fs.querySelector("legend");
      if (lg) return textOf(lg);
    }
    const rg = members[0].closest && members[0].closest('[role="radiogroup"],[role="group"]');
    if (rg) {
      const l = labelsOf(rg);
      if (l.length) return l.join(" ");
    }
    // smallest container that holds all members
    let c = members[0].parentElement;
    while (c && !members.every((m) => c.contains(m))) c = c.parentElement;
    for (let hops = 0; c && hops < 3; hops++, c = c.parentElement) {
      let t = textOf(c);
      for (const o of optionLabels) if (o) t = t.replace(o, " ");
      t = clean(t);
      if (t) return t.slice(0, 300);
    }
    return "";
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

  const PLACEHOLDER_RX = /^(|-+|select.*|choose.*|please select.*|bitte (wählen|auswählen).*|auswählen.*|wählen.*|keine auswahl|\.\.\.)$/i;
  // Inside a CAPTCHA widget. The send button or the form itself may carry the site key of an invisible check; they are
  // none.
  const inCaptcha = (el) => {
    const box = el.closest && el.closest(".g-recaptcha, .h-captcha, .cf-turnstile, .frc-captcha, [data-sitekey]");
    return !!box && !/^(BUTTON|INPUT|FORM|BODY)$/.test(box.tagName);
  };
  const fields = [];
  const seenGroups = new Set();
  const TEXT_TYPES = new Set(["", "text", "email", "tel", "url", "number", "search", "date", "month", "week", "time", "datetime-local"]);

  for (const el of all) {
    if (inCaptcha(el)) continue;
    const t = el.tagName;
    if (t === "INPUT") {
      const type = (el.getAttribute("type") || "").toLowerCase();
      if (["hidden", "submit", "button", "image", "reset"].includes(type)) continue;
      if (type === "file") {
        if (inHiddenSection(el)) continue;
        const id = tag(el);
        let rawLabel = labelOf(el) || contextLabel(el.parentElement || el);
        if (!rawLabel || GENERIC_UPLOAD_RX.test(rawLabel.split(" | ")[0].trim())) rawLabel = uploadContext(el) || rawLabel;
        const label = rawLabel;
        fields.push({ id, kind: "file", label, required: isRequired(el, label), accept: el.accept || "",
          name: el.name || "", html_id: el.id || "",
          multiple: !!el.multiple, value: el.files && el.files.length ? Array.from(el.files).map((f) => f.name).join(", ") : "",
          hint: describedBy(el) });
        continue;
      }
      if (type === "radio" || type === "checkbox") {
        const name = el.name;
        const vis = visible(el) || (el.labels && Array.from(el.labels).some(visible)) || (el.closest("label") && visible(el.closest("label")));
        if (!vis) continue;
        const root = el.getRootNode();
        const members = name && root.querySelectorAll
          ? Array.from(root.querySelectorAll(`input[type="${type}"][name="${CSS.escape(name)}"]`))
          : [el];
        if (type === "checkbox" && members.length <= 1) {
          const id = tag(el);
          const label = labelOf(el);
          fields.push({ id, kind: "checkbox", label, required: isRequired(el, label), value: el.checked ? "checked" : "",
            hint: describedBy(el) });
          continue;
        }
        const key = `${type}:${name}`;
        if (seenGroups.has(key)) continue;
        seenGroups.add(key);
        const options = members.map((m) => ({ id: tag(m), label: clean(labelsOf(m).join(" ")) || m.value, checked: m.checked }));
        const id = tag(members[0]);
        const question = groupQuestion(members, options.map((o) => o.label));
        fields.push({ id, kind: type === "radio" ? "radio" : "checkbox_group", label: question,
          required: members.some((m) => m.required) || /\*/.test(question), options,
          value: options.filter((o) => o.checked).map((o) => o.label).join("; ") });
        continue;
      }
      if (!visible(el) || ariaHidden(el) || shimInput(el)) continue;
      if (type === "password") {
        const id = tag(el);
        fields.push({ id, kind: "password", label: labelOf(el), required: !!el.required, value: "" });
        continue;
      }
      if (!TEXT_TYPES.has(type)) continue;
      const id = tag(el);
      const label = labelOf(el);
      const role = el.getAttribute("role");
      const combo = role === "combobox" || el.getAttribute("aria-autocomplete") === "list" || !!el.getAttribute("aria-controls") && el.getAttribute("aria-expanded") !== null;
      fields.push({ id, kind: combo ? "combobox" : (type === "date" ? "date" : "text"), input_type: type || "text",
        label, required: isRequired(el, label), value: el.value || (combo ? chosenValue(el) : ""), hint: describedBy(el),
        autocomplete: el.getAttribute("autocomplete") || "", name: el.name || "", html_id: el.id || "",
        max_length: el.maxLength > 0 ? el.maxLength : 0, invalid: el.getAttribute("aria-invalid") === "true" });
    } else if (t === "TEXTAREA") {
      if (!visible(el) || ariaHidden(el) || shimInput(el)) continue;
      const id = tag(el);
      const label = labelOf(el);
      fields.push({ id, kind: "textarea", label, required: isRequired(el, label), value: el.value || "",
        hint: describedBy(el), max_length: el.maxLength > 0 ? el.maxLength : 0, name: el.name || "",
        invalid: el.getAttribute("aria-invalid") === "true" });
    } else if (t === "SELECT") {
      if (!visible(el) && !(el.parentElement && visible(el.parentElement))) continue;
      const id = tag(el);
      const label = labelOf(el);
      const options = Array.from(el.options).slice(0, 250).map((o) => ({ label: clean(o.text), value: o.value }));
      const chosen = Array.from(el.selectedOptions).filter((o) => o.value !== "" && !PLACEHOLDER_RX.test(clean(o.text)));
      fields.push({ id, kind: "select", label, required: isRequired(el, label), multiple: !!el.multiple, options,
        value: chosen.map((o) => clean(o.text)).join("; "), name: el.name || "",
        invalid: el.getAttribute("aria-invalid") === "true" });
    } else if (el.isContentEditable && el.getAttribute("contenteditable") !== null && !(el.parentElement && el.parentElement.isContentEditable)) {
      if (!visible(el)) continue;
      const id = tag(el);
      const label = labelOf(el);
      fields.push({ id, kind: "richtext", label, required: isRequired(el, label), value: textOf(el).slice(0, 500) });
    } else {
      const role = el.getAttribute && el.getAttribute("role");
      // Workday: selects are <button aria-haspopup="listbox"> without any role attribute
      const listButton = !!el.getAttribute && el.getAttribute("aria-haspopup") === "listbox" && (role === "button" || t === "BUTTON");
      if ((!role && !listButton) || !visible(el)) continue;
      if ((role === "combobox" || listButton) && t !== "INPUT") {
        const id = tag(el);
        const label = labelOf(el);
        const shown = textOf(el).slice(0, 120);
        fields.push({ id, kind: "combobox", label, required: isRequired(el, label),
          value: PLACEHOLDER_RX.test(shown) ? "" : shown });
      } else if ((role === "radio" || role === "checkbox" || role === "switch") && !el.querySelector("input")) {
        // An ARIA radio or checkbox is named by its own label or text; the context would merge its neighbours.
        const id = tag(el);
        const own = el.getAttribute("aria-label") || (el.getAttribute("aria-labelledby") ? labelOf(el) : "") || textOf(el);
        const label = clean(own).slice(0, 300) || labelOf(el);
        fields.push({ id, kind: role === "radio" ? "aria_radio" : "aria_checkbox", label,
          required: isRequired(el, label), value: el.getAttribute("aria-checked") === "true" ? "checked" : "" });
      } else if (role === "group" || role === "radiogroup") {
        const btns = Array.from(el.querySelectorAll("button[aria-pressed]")).filter(visible);
        if (btns.length >= 2) {
          const options = btns.map((b) => ({ id: tag(b), label: textOf(b), checked: b.getAttribute("aria-pressed") === "true" }));
          const id = tag(el);
          const question = groupQuestion(btns, options.map((o) => o.label)) || labelOf(el);
          fields.push({ id, kind: "radio", label: question,
            required: isRequired(el, question), options,
            value: options.filter((o) => o.checked).map((o) => o.label).join("; ") });
        }
      }
    }
  }

  // Buttons and links that drive the flow ("open external page" leads to the employer's form).
  const ACTION_RX = /apply|bewerb|extern|stellenanzeige|original|unternehmens|submit|absenden|senden|send|weiter|next|continue|fortfahren|review|überprüf|ueberpruef|start|jetzt|interessiert|upload|hochladen|lebenslauf|resume|cv|manuell|manually|accept|akzeptier|zustimm|agree|allow|ablehn|reject|decline|deny|notwendig|erforderlich|essenziell|necessary|essential|alle|cookie|ok\b|got it|verstanden|schließen|close|autofill|ausfüllen/i;
  const AUTOFILL_RX = /(apply|bewerben) (with|via|mit|über) (linkedin|xing|indeed|google|seek|stepstone)|mit (linkedin|xing|indeed) bewerben|easy apply|auto-?fill|automatisch ausfüllen|(aus|mit) (dem |meinem )?lebenslauf (ausfüllen|befüllen|übernehmen|bewerben)|lebenslauf (importieren|hochladen und ausfüllen)|import (from )?(your )?(resume|cv)|(resume|cv) (import|parsing|autofill)|fill (out )?(the form )?(from|with) (your )?(resume|cv)|apply with (your )?(resume|cv)|mit lebenslauf bewerben|quick ?apply/i;
  const found = [];
  for (const el of all) {
    if (inCaptcha(el)) continue;
    const t = el.tagName;
    const role = el.getAttribute && el.getAttribute("role");
    const isBtn = t === "BUTTON" || (t === "INPUT" && /^(submit|button)$/i.test(el.type)) || role === "button" || role === "tab" || role === "link" || t === "A";
    if (!isBtn || !visible(el)) continue;
    if (el.getAttribute("aria-haspopup") === "listbox" && (role === "button" || t === "BUTTON")) continue; // a select
    const text = clean(textOf(el) || el.value || el.getAttribute("aria-label") || el.title || "").slice(0, 120);
    if (!text) continue;
    if (t === "A" && !ACTION_RX.test(text)) continue;
    const isNativePortalApply = (/(linkedin|indeed)\.[a-z.]+$/i.test(window.location.hostname)) && /(easy apply|einfach bewerben|indeed bewerbung|apply now|jetzt bewerben)/i.test(text);
    const isAutofill = !isNativePortalApply && AUTOFILL_RX.test(text);
    const COOKIE_TEXT_RX = /\b(all\s+cookies|alle\s+cookies|cookies?\s+(ablehnen|reject|decline|akzeptieren|accept)|cookie[-\s]?(einstellungen|settings|preferences)|nur\s+(notwendige|erforderliche|essenzielle)\s+cookies|only\s+(necessary|essential|required)\s+cookies)\b/i;
    const btn = { id: tag(el), text, kind: t === "A" ? "link" : (el.type === "submit" || /submit/i.test(el.getAttribute("type") || "") ? "submit" : "button"),
      href: t === "A" ? (el.href || "").slice(0, 300) : "", disabled: !!el.disabled || el.getAttribute("aria-disabled") === "true",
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
    const el = all.find((e) => e.getAttribute && e.getAttribute("data-gaj") === f.id);
    f.form = el ? formKey(el) : "";
    f.section = el ? sectionOf(el) : "";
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
