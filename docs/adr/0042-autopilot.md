# 0042. The autopilot applies on its own

- Status: accepted; the levels are superseded by [0044](0044-agent-without-a-language-model.md)
- Date: 2026-12-24
- Deciders: maintainer

## Context and problem statement

getafjob was built so that nothing happens without the user: no search, no application, no submit. Measured on
2026-12-23, that left nothing automatic. With the level "autonomous" none of the test applications went out without two
interventions, 82 % of 438 real forms raised a question, and on 51 of 56 live pages the runner stopped before the send
button, 36 times at a CAPTCHA script nobody could see.

## Decision outcome

The user sets the limits once, then the autopilot searches, fills in and sends within them.

1. **Mode.** Off, "I check each one", "Send on its own". Starting the autopilot also starts the search. It picks only
   jobs whose title is one of the user's or close to one; a posting that merely reads like the profile is theirs to pick.
2. **Mandate.** One recorded consent covers what an application cannot go out without: the privacy notice and terms of a
   form, and that the data is true. Never marketing, talent pools, background checks, recordings or signatures. Those
   that hold for every employer (background checks, recordings, later jobs, no relatives at the employer, no non-compete)
   are statements the user ticks one by one; an empty one is asked every time.
3. **The rule** before a submit asks for a look when: the mode says so, the fit is below the user's threshold, the daily
   limit is reached, a value has no source, a required field is open, the form shows errors, or the form is on a site
   that does not belong to the job. A job the user picked needs neither fit nor quota: picking it was the yes.
4. **A fuse instead of maturity.** Submits through one application system that keep failing send applications there to
   the user until it works again. New systems start working at once.
5. **The server answers** what the runner leaves open (`internal/answers`): mandate, saved answers, facts from the
   profile, optionally a language model. Every answer is stored sealed with its basis; the submit accepts no other. A
   fact nobody gave is never made up, and yes/no facts know when nobody answered.
6. **Stops** are sorted by who can solve them. Technical ones are tried again after 5 minutes, 1 hour and 6 hours, never
   after the user had the browser. One answer continues every application that waits for it.
7. **After the click** the page decides: confirmed, sent, refused or unclear. A refused form has sent nothing and its run
   goes on; its register entry is void and the next submit replaces it. An unclear one is never sent again.
8. **Fairness.** Users take turns, one run per user and site at a time, three per site for everyone. The daily limit
   always holds.

Humans still solve CAPTCHAs, codes and sign-ins (ADR 0015), values keep their provenance (ADR 0013), and nothing is sent
twice (ADR 0014).

### Consequences

- Good, because a user with a complete profile is needed only where a site wants a human.
- Bad, because a wrong answer reaches an employer without a look. Answers therefore prefer an open question to a guess,
  and the share of wrong ones is measured on real forms.
- Replaces ADR 0016 and 0028; ADR 0030 applies to jobs of the autopilot and of the user alike.
