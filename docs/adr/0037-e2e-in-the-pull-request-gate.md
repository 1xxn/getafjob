# 0037. The pull request gate runs the same stack as main, e2e journeys included

- Status: accepted
- Date: 2026-12-02
- Deciders: maintainer
- Supersedes: the pull request gate of [0026](0026-ci-pipeline-build-once.md)

## Context and problem statement

0026 moved the e2e journeys out of the pull request gate and accepted that an e2e failure shows after the merge.
On 2026-12-01 a change of the type scale (#648) passed the gate and broke an accessibility check of the journeys
(target size of the profile gap links, #654). Main stayed red for five commits until the fix, and main had to be
rewritten so that every commit on it passes. A red main commit is not acceptable.

## Decision drivers

- Every commit on main passes every check; a failure must show on the pull request, never after the merge.
- The gate checks what main checks: the same images, fixtures, Compose rehearsals and journeys.
- Build once per run, caches written from main only (unchanged from 0026).

## Considered options

1. Keep 0026: journeys after the merge, fix forward.
2. A smoke e2e in the gate, the full journeys after the merge.
3. The full stack with the journeys in the gate for every change that is not documentation only.

## Decision outcome

Chosen option 3. A smoke run would not have caught #654 (a phone check of one page), and a partial gate leaves the
same gap. The stack takes about ten minutes per pull request; that is the price of a main that never turns red.

- `changes` sets `stack` like `go`: anything but documentation runs `stack.yml` with the journeys.
- Main keeps its own run per commit (0026): it publishes the tested images and deploys staging.
- A pull request is merged only when its checks ran on the current head of main; when main moved, update the
  branch first and wait for the new run.

### Consequences

- Good, because a journey failure blocks the merge instead of turning main red.
- Bad, because a pull request takes about ten minutes instead of three, and a flaky journey blocks it until rerun.
