# 0044. An agent that needs neither its user nor a language model

- Status: accepted
- Date: 2026-12-25
- Deciders: maintainer

## Context and problem statement

After ADR 0042 half of the forms still raised a question, a third of the postings never got to their form, and the user
managed 25 settings. A language model would answer much of that, but the product must not rest on one: it costs money for
every application and makes the product depend on one provider.

## Decision outcome

1. **Read first, then choose** (`internal/foresight`). Forms are read before a job is picked and checked per user. Ready
   jobs go first, then unread ones; a form with an open question waits and is only taken when nothing else is left. A
   form that shows the job is not for the user leaves it out. Questions are sorted by how many jobs an answer unlocks.
2. **A settled profile.** The user confirms once that what the profile does not name, they have not done. Then questions
   about technologies, tools and activities have an honest answer, also no. Never for legal, medical or personal matters.
3. **The user's own words.** Drafts from the CV for a few topics, confirmed once, serve letters and text fields. Letters
   and CVs (`internal/documents`) reorder and quote; they add nothing.
4. **One guard** (`internal/answers/guard.go`): every derived answer has to cover the whole question. When in doubt the
   question stays open.
5. **Wrong answers happen** (4 % of unread forms). So the first three applications wait for the user's look, with what the
   agent concluded on top; a correction counts for all later forms.
6. **Mail closes the loop** (`internal/tracking`): application addresses, codes and links for waiting runs, confirmations,
   rejections and invitations with undo. An unproven sender changes nothing.
7. **Accounts at employers** only with a permission of their own, passwords sealed per user.
8. **Checks for people** are collected. A run that meets one gives its browser back and waits for a round with the user.
9. **The interface** has three places, Agent, Applications, About me, and speaks in sentences. Settings are said, not set.

The language model of ADR 0042 stays an option behind a key and the user's consent. No number above counts on it.

### Consequences

- Good, because the agent works for a user who never answers anything, and running it costs a server.
- Bad, because the rules are many (about 14,000 lines in answers and planner) and new wordings keep turning up.
- Bad, because letters are plain, and a CV in one language gives a thin letter in the other.
- SmartRecruiters and other sites with a bot check in front need the user.
- Changes ADR 0042 (choice, stops), 0033 and 0036 (navigation and pages).
