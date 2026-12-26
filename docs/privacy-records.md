# Records for data protection

Templates for the person who runs an instance in Germany or the EU. They say what the code does; whether that is enough for your case is a question for a lawyer. **Nobody has checked them.**

## Record of processing (Art. 30 GDPR)

Controller: name, address, mail (as in the imprint). Data protection officer: name, or "none, because ...".

| | Accounts and applications | Contracts and payment | Support | Operation |
|---|---|---|---|---|
| Purpose | Find jobs, fill in and send applications, follow the answers | Sell plans, invoices, cancellation | Answer questions | Keep the service running and safe |
| Persons | Users; contacts at companies in mails | Paying users | Users and visitors who write | Users, visitors |
| Data | Mail, name, contact data, CV, career, answers to forms, documents, pictures of forms, mails of the application mailbox. Special categories only when a user writes them into a CV or an answer | Mail, plan, amounts, Stripe's customer number, declarations. No card data | Messages, account | Times of sign-ins, log of actions, errors, no IP addresses in the log of the web server |
| Legal basis (to be checked) | Contract, Art. 6 (1) b; consent for special categories, Art. 9 (2) a | Contract; legal duty, Art. 6 (1) c | Contract or legitimate interest | Legitimate interest, Art. 6 (1) f |
| Recipients | Companies the user applies to; the processors below | Stripe | | |
| Third countries | Only when the user applies there or a processor below is there | Stripe, USA | | |
| Deleted | With the account; pictures and steps after 90 days, original mails after 30 days. Backups: keys after 7 days, everything after 5 weeks | Declarations 3 years, invoices as the tax law says (at Stripe) | see the privacy policy | 60 days (backups' log), alerts 30 days |

Measures (Art. 32): contents sealed per account (AES-256-GCM) with a key that goes with the account; rows separated in the database; passkeys; browsers in containers of their own without a way into the network; encrypted backups in another place, restored for a test every night; signed releases; alerts. Details: [architecture.md](architecture.md#4-security-model).

## Processors

Sign a contract (Art. 28) with each before users come, and name them in `GETAFJOB_OPERATOR_PROCESSORS`; the privacy policy shows that line.

| Who | What for | Data | Contract signed |
|---|---|---|---|
| Hosting | Server | Everything, contents sealed | |
| Mail provider | Sign-in links, notices, application addresses | Address, text of the mails | |
| Place for backups | Backups | Encrypted, the provider has no key | |
| Stripe (when plans are sold) | Payment | Mail, plan, amounts | |
| Google (with its sign-in) | Sign-in | Address, that somebody signs in | |
| Anthropic (with an API key) | Answers to form questions of users who allow it | Questions, posting, parts of the profile | |
| Chrome Web Store, Google (browser extension) | Download and updates | None of the account; Google sees who installs the extension | |
| GitHub (program for the own computer) | Download and updates | None of the account; GitHub sees the address of who downloads and of each program that looks for an update | |
| GitHub (status page) | Page about the state of the service | None of users; GitHub sees who opens the page | |

An impact assessment (Art. 35) is likely needed: an automatic service sends applications for people and may meet special categories of data. Start with the question whether decisions fall under Art. 22: rules decide what is sent, and the user can look at everything before.

## Data breach

The authority has to know within **72 hours** after you do (Art. 33), the users at once when the risk for them is high (Art. 34).

1. Note the time you learned of it, and from whom.
2. Stop it: `getafjob sending hold`, `getafjob maintenance on`. Do not delete anything and do not reinstall: `getafjob compose logs --no-color > /root/breach.log`, copy the audit log, make a snapshot of the server.
3. Close the way in, then change the keys ([operations.md](operations.md#keys)) and end all sessions of those concerned (`getafjob admin sign-out -email ...`).
4. Find out: which data, how many people, since when? A copy of the database without `master_key` shows names, addresses, mail, matches and states, but not the sealed contents. With the key it shows everything.
5. Write to the authority of your state, also when you do not know everything yet: what happened, categories and number of people, likely consequences, what you did, whom to ask. No risk for anybody: note why you did not write.
6. Write to the users when the risk is high, in plain words: what happened, what it means for them, what they should do.
7. Keep a record in any case (Art. 33 (5)).

## Accessibility statement

The Barrierefreiheitsstärkungsgesetz asks for one from services for consumers; the smallest companies that offer services are exempt (fewer than ten people and at most two million euros a year), which a lawyer should confirm. Text for the page:

English:

> We want everybody to be able to use getafjob. The pages follow the Web Content Accessibility Guidelines (WCAG) 2.2, level AA. We test them automatically with every change, by keyboard, on small screens and in both color schemes.
>
> What does not work yet: the live view of a form shows the page of the employer as a picture, which a screen reader cannot read. Instead, answer the questions in getafjob, or open the page of the employer yourself. Pages of employers and the documents they send are not ours.
>
> Something stands in your way? Write to {mail}. We answer within two weeks. If we do not agree, you can turn to the market surveillance authority of the states for accessibility (Marktüberwachungsstelle der Länder für die Barrierefreiheit von Produkten und Dienstleistungen, MLBF).

German:

> Alle sollen getafjob benutzen können. Die Seiten folgen den Web Content Accessibility Guidelines (WCAG) 2.2, Stufe AA. Wir prüfen sie bei jeder Änderung automatisch, mit der Tastatur, auf kleinen Bildschirmen und in beiden Farbschemata.
>
> Was noch nicht geht: Die Live-Ansicht eines Formulars zeigt die Seite des Arbeitgebers als Bild, das ein Screenreader nicht lesen kann. Beantworte die Fragen stattdessen in getafjob oder öffne die Seite des Arbeitgebers selbst. Seiten von Arbeitgebern und die Dokumente, die sie schicken, sind nicht von uns.
>
> Etwas steht dir im Weg? Schreib an {mail}. Wir antworten innerhalb von zwei Wochen. Wenn wir uns nicht einig werden, kannst du dich an die Marktüberwachungsstelle der Länder für die Barrierefreiheit von Produkten und Dienstleistungen (MLBF) wenden.
