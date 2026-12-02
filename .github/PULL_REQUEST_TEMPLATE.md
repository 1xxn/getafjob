Closes #

## Problem

<!-- What is wrong or missing, and why it matters. -->

## Solution

<!-- What this change does and why this approach was chosen. -->

## Tests

<!-- New or updated tests and how you verified them (e.g. go tool task check). -->

## Checklist

- [ ] Fictional data only (no real names, mails, CVs, paths, or screenshots)
- [ ] Guard rails preserved (browser sandbox, field provenance, single submit register, human-only checks)
- [ ] UI strings added to both English and German catalogs (`en.json`, `de.json`), backend errors use codes + params
- [ ] UI changes: the changed pages checked in the `e2e-screenshots` artifact (`TestTour_*`, desktop light and dark, phone) against `docs/layout.md`: template and width, spacing, empty states, long texts
- [ ] Tests, linters, and documentation (`README.md`, `docs/`) updated where behaviour changed
