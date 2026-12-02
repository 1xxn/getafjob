# Content style

How the UI talks to job seekers. Words come from the glossary in
[ADR 0036](adr/0036-start-as-inbox-and-application-phases.md); this page covers voice, length and format. Operator
pages (Admin, maintenance) may use technical words.

## Voice

- Talk to the user: "you" in English, "du" in German. Never "Sie".
- Say what happens, not who does it. "Forms are filled out for you", not "getafjob fills out forms". The product
  name appears only on public pages and in mails.
- Guide, don't explain. Tell the next step ("Answer the questions"), not how the system works.
- Plain words. No engine terms (run, queue, runner, token, crawl, VAPID) and no exclamation marks.
- Same thing, same word, on every page. A button says what it does ("Review and send", not "OK").

## Length

- One idea per sentence. No semicolons: split the sentence.
- Sentences stay under about 120 characters. A page needs no sentence under its title when the title and the content
  say enough.
- Hints sit next to the field or action they explain, not in a box on top of the page. Empty states say what to do
  next in one sentence.
- Labels and buttons in sentence case: "Save search", not "Save Search".

## Format

- Dates in running text come from `views.Since`: relative within a week ("2 h ago", "vor 3 Tagen"), then the date
  ("Nov 23", "23. Nov."). Appointments use `views.DateTime` ("Nov 23, 15:00"). No time zone in the text; the exact
  time with zone goes into the `title` of a `<time>` element.
- Numbers with the user's locale. Fit as a word first, the number second: "Good fit · 65".
- Placeholders such as `{first_name}` appear only where the user writes snippets, as code. Elsewhere they are filled
  or the text is not used.
- Native controls show catalog text too: no browser default like "Choose file".

## Checks

The catalog tests reject retired words, the formal "Sie", semicolons, keys no code uses and English labels in title
case (`internal/platform/i18n`, `internal/web/catalogkeys_test.go`). Write the English string first, then the
German one with the same meaning and length.
