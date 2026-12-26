# 0045. The browser extension sends from the user's own connection

- Status: accepted
- Date: 2026-12-26
- Deciders: maintainer

## Context and problem statement

Some application systems look at where an application comes from. Greenhouse rates applications as risky when they come from
a data center or when the place of the applicant and of the address do not fit
([support article](https://support.greenhouse.io/hc/en-us/articles/42738009117467)); Ashby looks at device and address, too
([documentation](https://docs.ashbyhq.com), "Fraudulent applications"). A server that applies for several people looks
exactly like that. The program for the own computer solved it, but hardly anybody downloads one for this.

## Considered options

- Rented residential addresses. They would only deceive, and [ADR 0015](0015-humans-handle-checks-no-disguise.md) rules
  disguise out.
- The program for the own computer: unsigned, a second browser, something to install.
- The browser extension with the engine in JavaScript: planner, guard and submit register would exist twice.
- The browser extension as hands, the engine stays on the server.

## Decision outcome

The extension is the normal way, the program stays for advanced users.

1. **The run works in `serve`** (`internal/gateway/home.go`), with the same agent, engine, planner, limits and submit register
   as every other run. `browser.Page` is either a page of our own Chromium or a `browser.Far`: then each step travels to the
   extension (`ExtensionService.Next`, one numbered step at a time, long poll) and its result comes back.
2. **No code travels.** The extension ships the functions the engine calls in a page (`content/page.js`, generated from
   `internal/runner/browser`) and calls them by name.
3. **It opens only Greenhouse and Ashby**, whatever the server says (`extension/sites.js`), and asks the browser only for these
   and the site of the instance. A lease for an extension therefore covers only their forms, and Greenhouse forms that an
   employer shows in a page of its own, by their address on Greenhouse.
4. **Never twice.** A step the browser was stopped in counts as "interrupted" and is not repeated. A submit without a result
   becomes `submit_unknown`, as everywhere.
5. **Nothing is hidden.** Clicks and input are script events and look like it, there are no pauses to look human, and a page
   that wants a person gets one: the tab stays, a quiet notice says so, and the run goes on when the page is content.
6. **One connection**: the device token of the extension also opens `/api/v1/assist` (save a job, fill in a form). It is made
   with a click on the settings page; a code is the fallback.

## Consequences

- Good: nothing to download, the real browser of the user, one engine for all ways.
- Bad: a run needs an open browser and a few hundred small requests. `serve` holds its state in memory, so a restart ends it
  (it is queued again) and several `serve` processes would need sticky routing, as the live view already does.
- Bad: there are no screenshots of these runs; the proof is what stood in the fields and the text and address of the last page.
- Bad: `serve` has no browser, so letters and tailored CVs are printed by a runner of the server.
