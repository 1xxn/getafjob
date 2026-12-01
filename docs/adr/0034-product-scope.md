# 0034. Product scope

- Status: accepted
- Date: 2026-12-01
- Deciders: maintainer

## Context and problem statement

Next to the core loop (find, fit, apply, review, track) getafjob has three ways to run applications, portal Easy
Apply, three notification channels, mailbox tracking, three tracking views and admin tooling. Everything is visible
and none of it is finished to the same level. What gets the design effort, and what waits?

## Decision drivers

- Product quality for the core loop before breadth.
- getafjob has one main user today, so usage data cannot decide; value and cost can.
- Nothing is deleted that might be needed later without a reason; new features stay possible.

## Considered options

1. Keep everything visible and polish all of it.
2. Core gets the effort; optional features wait behind operator switches; a few views go.

## Decision outcome

Chosen option: 2.

- **Core:** sources and dedupe; fit with reasons, embeddings and learned weights; jobs with saved searches and
  hiding; applying in the server browser with questions, take over and review; profile with CV import, documents,
  answers and snippets; applications with notes and interview dates; mail and Web Push; passkeys, sessions, export,
  delete; the admin area and CLI.
- **Merged:** Live, Questions and Approvals into the Inbox; Applications, Pipeline, Tracker and Activity into
  Applications ([0033](0033-navigation-and-settings.md)).
- **Behind an operator switch, off by default and invisible while off:** portal Easy Apply, the browser extension,
  the home runner, ntfy, mailbox tracking. Each gets one settings entry written for job seekers when switched on.
- **Removed:** the pipeline view "Compact"; `/tracker` and `/activity` as pages (the bell keeps the feed);
  `admin load-test` leaves the user docs but stays in the CLI.
- New features can still be added when the work needs them.

### Consequences

- Good, because design work goes where the user spends time.
- Good, because optional features keep their code and tests.
- Bad, because a switched-off feature can rot unnoticed; its tests keep running.

## More information

Proposal: #633. Review: #634.
