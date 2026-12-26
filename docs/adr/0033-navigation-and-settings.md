# 0033. Navigation and settings

- Status: accepted; navigation superseded by [0036](0036-start-as-inbox-and-application-phases.md), settings by [0044](0044-agent-without-a-language-model.md)
- Date: 2026-12-01
- Deciders: maintainer
- Amends: [0025](0025-boosted-navigation-and-live-dock.md)

## Context and problem statement

The sidebar shows 13 entries in 6 groups from the first login. What needs the user is spread over Live, Questions
and Approvals; tracking over Applications, Pipeline, Tracker and Activity; profile pages appear twice. Job seeker
settings ask for IMAP hosts, ntfy topics, runner tokens and mention VAPID keys. How is the app organised?

## Decision drivers

- One place per object from [0032](0032-product-model-and-vocabulary.md); one place for everything that needs the user.
- The phone bar holds what is time critical.
- Job seekers decide what to search, how much to automate and how to be told; the operator sets up the instance.

## Considered options

1. Keep the sections and polish them.
2. Five sections, settings in the user menu, technical setup in the admin area.

## Decision outcome

Chosen option: 2.

| Section | Route | Content |
|---|---|---|
| Start | `/` | what is next: inbox items, new strong-fit jobs, applications in progress |
| Jobs | `/jobs` | list with detail, search, filters, saved searches, hidden jobs and companies |
| Inbox | `/inbox` | by urgency: take over, questions, review and send, unclear if sent, stopped |
| Applications | `/applications` | list or board; application page with Overview, Form, History |
| Profile | `/profile/{tab}` | Details, Documents, Answers, Snippets |

- Settings (Search, Automation, Notifications, Account) open from the user menu. Admins get one more entry, Admin.
- Phone bar: Start, Jobs, Inbox, Applications, Profile.
- Old routes redirect: `/live`, `/needs-input`, `/approvals` to `/inbox`; `/pipeline`, `/tracker`, `/activity` to
  `/applications`; `/documents`, `/answers`, `/texts` to `/profile/{tab}`; `/searches` to the jobs menu.
- The live dock of 0025 stays: a run can be watched from any page.
- Settings show only what a job seeker decides. Instance setup (SMTP, Web Push keys, ntfy server, time zone) and
  switches for optional features live in the admin area; a feature that is off is invisible to users. Fields
  appear only when their switch is on; native controls for time, number and country; one save model.

### Consequences

- Good, because 13 entries become 5 and nothing that needs the user hides on a third page.
- Good, because the job seeker never sees operator terms.
- Bad, because bookmarks to old pages rely on redirects.

## More information

Proposals: #627, #640. Scope of optional features: [0034](0034-product-scope.md).
