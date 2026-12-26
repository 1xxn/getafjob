# Store entry

Texts, pictures and answers for the Chrome Web Store and Edge Add-ons. Nothing is published yet.

Before the first upload the operator has to: pay for a developer account, enter the address of the privacy policy of the
service (`https://<your site>/privacy`), and check the answers below. Upload a zip of `extension/` without `store/`:

```sh
cd extension && zip -r ../getafjob-extension.zip . -x 'store/*'
```

## English

**Name:** getafjob

**Short description:** in `_locales/en/messages.json` (`appDescription`).

**Description:**

> Found a job somewhere on the web? One click puts it into your getafjob list, where your agent compares it with your profile.
>
> - Save this job: in the menu of the extension, or with a right click on the page.
> - Fill in this form: on an application form the extension shows which of your answers fit. After your yes it enters them. You
>   look at the form and send it yourself.
>
> You need an account at a getafjob site and connect the extension with a code from your settings there.
>
> The extension reads a page only when you click, and only that page. It talks to one address, your getafjob site. There are no
> ads and no statistics.

**Pictures:** `en-1.png`, `en-2.png` (1280 x 800). Icon: `../icons/128.png`.

## Deutsch

**Beschreibung:**

> Du hast irgendwo im Netz einen Job gefunden? Ein Klick, und er steht in deiner getafjob-Liste, wo dein Agent ihn mit deinem
> Profil vergleicht.
>
> - Diesen Job speichern: im Menü der Erweiterung oder mit einem Rechtsklick auf die Seite.
> - Formular ausfüllen: Auf einem Bewerbungsformular zeigt die Erweiterung, welche deiner Antworten passen. Nach deinem Ja trägt
>   sie sie ein. Du prüfst das Formular und schickst es selbst ab.
>
> Du brauchst ein Konto auf einer getafjob-Seite und verbindest die Erweiterung mit einem Code aus deinen Einstellungen dort.
>
> Die Erweiterung liest eine Seite nur, wenn du klickst, und nur diese Seite. Sie spricht mit einer einzigen Adresse, deiner
> getafjob-Seite. Es gibt keine Werbung und keine Statistik.

**Bilder:** `de-1.png`, `de-2.png`.

## Privacy form

| Question | Answer |
|---|---|
| Single purpose | Take jobs and application forms the user has open to their own getafjob account: save the job, fill in the form |
| `activeTab`, `scripting` | After a click the extension reads the job, or the fields of the form, of the page in front |
| `contextMenus` | "Save this job" in the menu of a page |
| `storage` | Address of the user's getafjob site, the access to it and the name of the user |
| Optional access to sites | Asked for once, for the one address the user types: the user's getafjob site |
| Remote code | No |
| Data that is collected | Website content: title, description and job markup of a page the user saves; labels of the fields of a form the user wants filled in. Authentication information: the access to the user's getafjob site, on this computer only. Personally identifiable information: the user's own answers, shown and entered on the page |
| Where it goes | Only to the getafjob site the user connected |
| Sold, used for anything else, or for credit | No, no, no |
