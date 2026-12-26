# 0036. Start as the inbox, application phases and the final vocabulary

- Status: accepted; navigation superseded by [0044](0044-agent-without-a-language-model.md), the vocabulary holds
- Date: 2026-12-02
- Deciders: maintainer
- Supersedes: the navigation of [0033](0033-navigation-and-settings.md) and the states and glossary of
  [0032](0032-product-model-and-vocabulary.md)

## Context and problem statement

0033 gave the inbox its own section next to Start. Building it showed three questions mixed up: what needs me,
what is getafjob doing now and next, and where do my applications stand. A separate inbox duplicated the to-do list
of Start, and the queue had no clear home: in the inbox it mixed the user's tasks with getafjob's. Which page answers
which question, and which words does the UI use?

## Decision outcome

One place per question:

| Question | Place |
|---|---|
| What needs me? | **Start**: "Needs you", most urgent first, the open item beside the list; then "Now" and "Next"; then new jobs |
| What does getafjob do now and next? | **Start** (short) and the phases "Planned" and "In progress" of Applications; the live dock on every page |
| Where do my applications stand? | **Applications**: one lifecycle, as a board (default) or a list |

Sections: **Start** (with a counter), **Jobs**, **Applications**, **Profile**. Settings in the user menu, Admin for
admins. The phone bar shows the four sections. Old pages redirect: Questions, Approvals, Live and the inbox to Start;
Pipeline, Tracker and Activity to Applications. The activity feed stays in the bell.

**Phases** of an application (internal states unchanged):

| EN | DE | Internal |
|---|---|---|
| Planned | Geplant | queued; paused ones show "Paused" |
| In progress | In Arbeit | running, submitting, needs_input, failed, submit_unknown; parked, except "not sent" |
| Sent | Gesendet | submitted, confirmed ("confirmed" as a detail) |
| Interview | Gespräch | interview |
| Offer | Angebot | offer |
| Closed | Beendet | rejected, withdrawn, skipped; parked as excluded, duplicate, company limit, email or external |

"Needs you" is a mark, not a phase: an application in progress that waits for the user carries one reason, Questions,
Take over, Review and send, Unclear if sent or Stopped. Paused (by the user or in the plan) needs nobody. In
"Planned" the user reorders, pauses, resumes and removes; removing means not applying (skip). From "Sent" on, the
user moves applications to interview, offer or closed. Saved jobs belong to Jobs, not to Applications.

**Glossary.** One word per concept and language; a catalog test rejects the replaced words, with a list of the
existing strings that still use them, which only shrinks.

| Concept | EN | DE | Not shown |
|---|---|---|---|
| posting | job | Job | Stelle, Treffer, match, Match |
| fit | Strong fit, Good fit, Weak fit (and 0 to 100) | Passt sehr gut, Passt gut, Passt kaum | score, Score, Punktzahl, Bewertung |
| form getafjob can fill | Fillable | Ausfüllbar | |
| start an application | Apply | Bewerben | |
| what needs the user | Needs you | Braucht dich | inbox, Eingang, Rückfrage, Freigabe |
| a run's question | question | Frage | |
| approval | Review and send | Prüfen und senden | approve, freigeben |
| live browser | Watch, Take over | Zuschauen, Übernehmen | run, Lauf, live center |
| order of planned applications | Planned, Next | Geplant, Als Nächstes | queue, Warteschlange |
| paused | Paused, Pause, Resume | Pausiert, Pausieren, Fortsetzen | parked, geparkt |
| remove from the plan | Don't apply | Nicht bewerben | |
| load new jobs | Refresh, Updated 2 h ago | Aktualisieren, Aktualisiert vor 2 Std. | crawl, crawlen, synchronisiert |
| application timeline | History | Verlauf | activity, Aktivität, tracker, pipeline |
| reusable answers, free text | Answers, Snippets | Antworten, Textbausteine | Antwortbank, Texte |
| automation | Suggest only, Review first, Automatic | Nur vorschlagen, Erst prüfen, Automatisch | autonomous, autonom |
| hide | Hide, Hide company | Ausblenden, Firma ausblenden | Überspringen, Arbeitgeber sperren |

Also never shown to job seekers: runner, token, VAPID, and the product name in running text.

### Consequences

- Good, because every question has one answer and the to-do list exists once.
- Good, because the queue becomes the first phase of the lifecycle instead of a technical list.
- Bad, because Start, Applications and most strings change; the catalog test keeps new strings in line meanwhile.

## More information

Review #634; issues #627 (navigation), #635 (glossary), #638 (copy), #639 (score and status).
