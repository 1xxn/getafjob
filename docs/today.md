# What holds today

The [decision records](adr/README.md) keep their first text, also when a later one changed them. This page says what is true now; where it and a record differ, this page is right.

| Topic | Today | Records |
|---|---|---|
| Shape | One Go binary with the roles serve, worker, runner, reader, mail, backup, migrate and admin; modules talk through ports wired in `internal/app` | 0002, 0003 |
| Database | PostgreSQL 19, pgx, sqlc, goose. Migrations only add; what an old version uses goes one release later. River is the queue | 0004 (written for 18), 0005 |
| Accounts | Rows separated by RLS, contents sealed per account. Passkeys, links by mail, Google where it is set up. Sign-up closed, waitlist or open | 0006, 0020, 0022, 0043 |
| Interface | Server-rendered with templ and htmx 4, English and German | 0009 (htmx 2 replaced by 0024), 0019, 0024, 0025, 0035 |
| Pages | Agent, applications, jobs, about me. Settings are one page | 0044, which changed the navigation of 0033 and 0036; the words of 0036 still hold |
| Applying | An agent the user switches on applies on its own; rules answer, every value has a source, nothing goes out twice | 0044, which replaced the levels of 0016 and 0042; 0013, 0014, 0028 |
| Checks | CAPTCHAs, codes and sign-ins are for people. No disguise | 0015 |
| Language model | None needed. With a key of the operator and the consent of the user, Claude answers what is left | 0027, 0044 (0012 is history) |
| Jobs | IT jobs in Germany, Austria and Switzerland, or remote. Every channel that may be read, new postings within minutes | 0034, 0038, 0039, 0040, 0041 |
| Matching | Rules and static embeddings, with weights learned per user | 0023, 0029, 0031 |
| Browsers | Own containers, no database, the web only through the egress proxy | 0007, 0008, 0011, 0030 |
| Running it | Compose on one server. Updates let running applications finish and go back by themselves. Backups in another place, restored for a test every night. Metrics and alerts on in production | 0017, 0021 (traces and logs are optional), [operations.md](operations.md) |
| Building | One pipeline builds and signs four images, the pull request runs everything | 0018, 0026, 0037 |
