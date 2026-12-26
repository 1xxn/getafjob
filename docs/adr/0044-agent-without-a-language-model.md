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
5. **Wrong answers happen** (3 of 75 unread forms on 25 December, 16 of 351 on the 26th). So the first three applications wait for the user's look, with what the
   agent concluded on top; a correction counts for all later forms.
6. **Mail closes the loop** (`internal/tracking`): application addresses, codes and links for waiting runs, confirmations,
   rejections and invitations with undo. An unproven sender changes nothing.
7. **Accounts at employers** only with a permission of their own, passwords sealed per user.
8. **Checks for people** are collected. A run that meets one gives its browser back and waits for a round with the user.
9. **The interface** has three places, Agent, Applications, About me, and speaks in sentences. Settings are said, not set.

10. **What is not certain is not done alone.** A posting that says only "Remote" is settled from its title, the demands in its
   text, its currency and the company's other jobs, else it stays "maybe". The same goes for signs of fraud and for postings
   online for more than a year. A word that turns a question around ("second", "net", "outside") leaves it open.

### What was tried for fewer questions (26 December)

- **Rewording by embeddings**: an open question was asked again in the closest of 2,151 known wordings. With the threshold
  of saved answers this opened no form in three samples; with a loose one about four of 257, and it brought wrong answers. Dropped.
- **More facts in the setup**: without one fact at a time, phone, salary, town and country open the most forms, and the setup
  asks for all of them. No fact it lacks would open more than three of about 900 forms. What waits are essays, places and
  single questions of one company.
- **More wordings**: they help on the forms they were read from and hardly on others. On two unread samples 61.7 and 63.3 % of
  the fitting forms were ready, against 61.7 and 62.0 % with the code before; 5.2 and 4.0 % had something wrong, against 6.3
  and 4.0 %. The goals of 65 % and 2 % are missed.
- **Fit**: 20 invented people, rules written before looking. 65 % fitted at first, 86 % after three changes (all parts fit is a
  fit, a title nobody asked for needs a close text, no manager roles by mistake). The goal of 90 % is missed; about half of the
  rest are towns within the usual radius, which the rules did not count.

The language model of ADR 0042 stays an option behind a key and the user's consent. No number above counts on it.

### Consequences

- Good, because the agent works for a user who never answers anything, and running it costs a server.
- Bad, because the rules are many (about 14,000 lines in answers and planner) and new wordings keep turning up.
- Bad, because letters are plain, and a CV in one language gives a thin letter in the other.
- SmartRecruiters and other sites with a bot check in front need the user.
- Changes ADR 0042 (choice, stops), 0033 and 0036 (navigation and pages).
