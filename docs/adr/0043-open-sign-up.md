# 0043. Open sign-up where the operator allows it

- Status: accepted
- Date: 2026-12-24
- Deciders: maintainer

## Decision outcome

`GETAFJOB_SIGNUP` says who may create an account: `closed` (invitations only, the default), `waitlist` or `open`.

- A sign-up is an invitation the visitor asks for: the mailed link proves the address and creates the account. No
  passwords, passkeys as before (ADR 0020).
- The answer never tells whether an address has an account. One address gets three mails a day, one client ten; known
  throwaway mail services are refused.
- Visitors see a product page, an imprint, a privacy policy and terms. They need an operator with name, address and mail,
  so both open modes refuse to start without one. Accepting the terms is recorded with their version.
- `GETAFJOB_APPLICATIONS_PER_MONTH` limits what a user may send in 30 days, `admin user-plan` changes it per user.
  Without them there is no limit.

### Consequences

- Good, because a hosted instance can take users without an admin.
- Bad, because the legal texts are a starting point only: the operator has to have them checked.
- Amends ADR 0020 (every account starts with an invitation) and ADR 0034 (product scope).
