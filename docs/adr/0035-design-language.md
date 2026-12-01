# 0035. Design language "Precise"

- Status: accepted
- Date: 2026-12-01
- Deciders: maintainer

## Context and problem statement

The UI has no identity: system font, a generic check box logo, one teal accent, every page "heading, explanation,
full-width card". Content widths, empty states, score and status formats differ by page, and two stylesheets carry
two token sets. Which design language does getafjob use?

## Decision drivers

- Looks like one product made by one team; calm enough for a stressful task.
- Dense where people scan (job list), airy where they decide (review).
- Self-hosted assets only (CSP, privacy); text contrast at least 4.5:1 in light and dark.

## Considered options

1. "Precise": Geist and Geist Mono, graphite neutrals, indigo action.
2. "Warm": Instrument Sans and Inter, paper ground, forest green action.
3. "Calm": IBM Plex, blue-grey ground, petrol action (close to today).

The three were compared on the Jobs and Inbox screens in light and dark.

## Decision outcome

Chosen option: 1, "Precise".

- **Type:** Geist (text and headings) and Geist Mono (numbers, fit), self-hosted variable fonts under the SIL Open
  Font License. Scale 12, 13, 14 (text), 16, 20, 26 px; headings tracked -0.015em.
- **Colour roles:** neutrals (graphite); action (indigo, light #4F46E5, dark #8B93FF) for buttons, links and
  selection; needs you (orange, light #C2410C, dark #FB923C) only for the inbox badge, timers and urgent items;
  fit (green, three steps: strong, good, weak in neutral); danger only for destructive actions.
- **Shape:** radius 4, 6 and 8 px, spacing in 4 px steps, borders instead of shadows.
- **Mark:** an arrow leaving a rounded square, next to the wordmark.
- **Components:** fit as number plus word; one job badge, "Fillable"; no sentence chips; buttons: one primary per
  view.
- Light by default, dark from the system setting, both selectable.
- The name stays: a private project held to product quality.

### Consequences

- Good, because the look carries meaning (colour roles) and is recognisable.
- Good, because one token set replaces two stylesheets' worth of values.
- Bad, because every page changes appearance at once; screenshots and visual tests need updating.

## More information

Proposal and comparison: #636. Layout rules: #637. Score and status: #639.
