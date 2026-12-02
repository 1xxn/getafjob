# 0032. Product model and vocabulary

- Status: accepted; states and glossary superseded by [0036](0036-start-as-inbox-and-application-phases.md)
- Date: 2026-12-01
- Deciders: maintainer

## Context and problem statement

The UI grew page by page and shows the engine instead of the job search: runs, queue, live, questions, approvals,
parked, pipeline, tracker and activity, and four words for a posting (Stelle, Job, Treffer, Match). The product
review (#634) found 14 nouns where a job seeker thinks in jobs, applications and replies. What is getafjob, for
whom, and which words does the UI use?

## Decision drivers

- One mental model a job seeker understands without knowing the engine.
- One word per concept and language, so pages cannot drift apart again.
- Product quality, although getafjob stays a private project with one main user.

## Considered options

1. Keep the engine terms and explain them better.
2. Three user objects with a fixed glossary; the engine stays behind them.

## Decision outcome

Chosen option: 2.

**Thesis.** getafjob finds tech jobs that fit you, fills in the applications you choose in a real browser, and
sends nothing you have not seen or allowed. It runs on a server of someone you trust, for a small circle, without an
AI reading your CV. The job seeker and the operator are different roles with different areas.

**Objects.** Job (a posting: new, saved, hidden, applied), Application (what is sent for one job), Profile (facts,
documents, answers, snippets, search wishes, automation). Runs, the queue, the live browser and the submit register
appear only inside an application ("Watch", "Take over", "History").

**Application states shown** (internal states stay):

| EN | DE | Internal |
|---|---|---|
| In progress | In Arbeit | queued, running, submitting |
| Needs you | Braucht dich | needs_input; parked for approval, answers, check, timeout or by the user; submit_unknown |
| Stopped | Angehalten | failed; parked for unreachable, no_confirm, runner_lost, form_rejected, other |
| Not sent | Nicht gesendet | skipped; parked for excluded, duplicate, company limit, email, external |
| Sent | Gesendet | submitted, confirmed |
| Interview | Gespräch | interview |
| Offer | Angebot | offer |
| Closed | Beendet | rejected, withdrawn |

**Glossary.**

| Concept | EN | DE |
|---|---|---|
| posting | job | Job |
| how well it fits | fit ("Good fit · 75") | Passung ("Passt gut · 75") |
| fit levels | Strong, Good, Weak | Sehr gut, Gut, Schwach |
| getafjob can fill the form | Fillable | Ausfüllbar |
| start an application | Apply | Bewerben |
| question during a run | question | Frage |
| approval before sending | Review and send | Prüfen und senden |
| what needs the user | Inbox | Eingang |
| live browser | Watch, Take over | Zuschauen, Übernehmen |
| reusable form answers | Answers | Antworten |
| reusable free text | Snippets | Textbausteine |
| load new jobs | Refresh | Aktualisieren |
| automation levels | Suggest only, Review first, Automatic | Nur vorschlagen, Erst prüfen, Automatisch |
| hide a job, a company | Hide, Hide company | Ausblenden, Firma ausblenden |
| tracking | Applications (List, Board), History | Bewerbungen (Liste, Board), Verlauf |

Never shown to job seekers: run, queue, parked, runner, crawl, token, and the product name in running text. A
catalog test enforces the glossary with an allow list.

### Consequences

- Good, because every page speaks the same language and a test keeps it so.
- Good, because the engine can change without changing the UI.
- Bad, because most catalog strings and several page names change at once.

## More information

Review: #634. Proposal and discussion: #635. Navigation: [0033](0033-navigation-and-settings.md).
