# Page layout

Every signed in page uses one of these templates. Widths and spacing are tokens in
`internal/web/static/ui.css`; components come from `internal/web/views/ui`. Words follow
[content-style.md](content-style.md).

| Template | Width | Pages |
|---|---|---|
| List with detail | full (`views.WidthFull`, 90rem) | Start, Jobs, Applications list |
| Board | full | Applications board |
| Detail page | full, main column and side column | Job, Application |
| Form page | `--form-w` (48rem), left aligned with the title | Profile, Documents, Answers, Snippets, Saved searches, Activity, setup steps |
| Settings section | settings navigation plus a `--form-w` column of cards | Settings, Account |
| Signed out | `--measure` (40rem), centered card | Sign in, invitation, privacy |

Rules:

- A page picks its template with `Page.Width`; it never sets its own `max-width`.
- Short fields share a row in `.form-grid` (two columns from 40rem): first and last name, postcode and city. Long
  texts and lists take the full column.
- A settings group is a card (`.set-section` or `.set-form`). A second heading inside a card starts a new part with
  a rule above it.
- An empty page or list uses `ui.EmptyState`, centered in its column. An empty part inside a section (a menu, a side
  panel, a sub list) is one muted line.
- An object's title in a list is a link in text color, underlined on hover (`a.apps-title`).
- One stylesheet: `ui.css`. Page specific rules live in its `layout` and `components` layers.
