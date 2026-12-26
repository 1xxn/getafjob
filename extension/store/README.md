# Store entry

Texts, pictures and answers for the Chrome Web Store and Edge Add-ons. Nothing is published yet.

Before the first upload the operator has to: pay for a developer account, enter the address of the privacy policy of the
service (`https://<your site>/privacy`), and check the answers below. Build the zip for the address of the service:

```sh
go run ./internal/device/extension -site https://<your site> -zip getafjob-extension.zip
```

Afterwards set `GETAFJOB_EXTENSION_URL` to the page in the store. For the review the store wants an account to try: make one
with an application waiting, and say where "Your browser" is in the settings.

## English

**Name:** getafjob

**Short description:** in `_locales/en/messages.json` (`appDescription`).

**Description:**

> Your getafjob agent finds jobs and writes the applications. Some companies look at where an application comes from: with this
> extension yours goes out from your own browser instead of our server.
>
> - Send: when an application to a company with Greenhouse or Ashby is waiting, the extension opens the form in a tab in the
>   background, fills it in with your answers, sends it once and closes the tab. The page in front of you stays there.
> - Your turn: when a page wants to know that a person is there, the extension tells you and waits. It solves and hides nothing.
> - Save this job: one click puts the job of any page into your list.
> - Fill in this form: on any other form it shows which of your answers fit, and enters them after your yes. You send it yourself.
>
> You need an account at getafjob. Open "Your browser" in the settings there, click the icon of the extension and then Connect.
> Pause and Disconnect are in the same menu.
>
> The extension works by itself only with Greenhouse, Ashby and getafjob. It reads any other page only when you click, and only
> that page. There are no ads and no statistics.

**Pictures:** `en-1.png`, `en-2.png` (1280 x 800). Icon: `../icons/128.png`.

## Deutsch

**Beschreibung:**

> Dein getafjob-Agent findet Jobs und schreibt die Bewerbungen. Manche Firmen schauen, woher eine Bewerbung kommt: Mit dieser
> Erweiterung geht deine aus deinem eigenen Browser raus statt von unserem Server.
>
> - Abschicken: Wartet eine Bewerbung bei einer Firma mit Greenhouse oder Ashby, öffnet die Erweiterung das Formular in einem
>   Tab im Hintergrund, füllt es mit deinen Antworten aus, schickt es einmal ab und schließt den Tab. Deine Seite bleibt vorn.
> - Du bist dran: Will eine Seite wissen, dass ein Mensch da ist, sagt dir die Erweiterung Bescheid und wartet. Sie löst und
>   versteckt nichts.
> - Diesen Job speichern: Ein Klick, und der Job einer beliebigen Seite steht in deiner Liste.
> - Formular ausfüllen: Bei jedem anderen Formular zeigt sie, welche deiner Antworten passen, und trägt sie nach deinem Ja ein.
>   Abschicken tust du selbst.
>
> Du brauchst ein Konto bei getafjob. Öffne dort in den Einstellungen „Dein Browser“, klicke auf das Symbol der Erweiterung und
> dann auf „Verbinden“. Pausieren und Trennen findest du im selben Menü.
>
> Von allein arbeitet die Erweiterung nur mit Greenhouse, Ashby und getafjob. Jede andere Seite liest sie nur, wenn du klickst,
> und nur diese Seite. Es gibt keine Werbung und keine Statistik.

**Bilder:** `de-1.png`, `de-2.png`.

## Permissions

| Permission | Why |
|---|---|
| Access to `*.greenhouse.io` and `*.ashbyhq.com` (asked for when connecting) | Opens the form of an application the user has in their list, fills it in and sends it |
| Access to the site of getafjob (asked for when connecting) | The account the applications belong to |
| `scripting` | Fills in the form in the tab the extension opened; after a click, reads the job or the form of the page in front |
| `activeTab` | The page in front, only after a click on the icon or in the menu |
| `alarms` | Asks once a minute whether an application waits, less often when none does |
| `notifications` | One quiet notice when a page needs the user |
| `contextMenus` | "Save this job" in the menu of a page |
| `storage` | Address of the site, the access to it, what the extension is doing |

## Privacy form

| Question | Answer |
|---|---|
| Single purpose | Take the user's job applications from their getafjob account to application forms and back: send, fill in, save a job |
| Remote code | No. The server names functions that are part of the extension (`content/page.js`) and gives them values |
| Data that is collected | Website content: the application forms the extension opens or the user points at, and the job of a page the user saves. Authentication information: the access to the user's getafjob site, on this computer only. Personally identifiable information: the user's own answers and files, entered into the form |
| Where it goes | To the getafjob site the user connected, and into the application form of the company |
| Sold, used for anything else, or for credit | No, no, no |
