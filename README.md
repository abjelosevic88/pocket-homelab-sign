<p align="center"><img src="web/public/favicon.svg" width="72" alt=""></p>
<h1 align="center">Pocket Sign</h1>
<p align="center">E-signatures on your own server. Send a PDF to people to sign — a contract, a quote, a consent form, a rental agreement — or sign one yourself. They sign from a link on any phone, without an account; you see who opened it and who signed, reminders go out on their own, and at the end everyone gets the signed PDF with a certificate of who signed when, digitally sealed so any change shows. Templates with a public link, signing one after another, access codes, an AI summary of what you are about to sign. People come from Pocket Contacts, the emails go from your own mailbox in Pocket Mail, the signed PDF lands in Pocket Documents or Pocket Files.<br>One Go binary, one SQLite file, one volume. Part of the Pocket apps; works on its own too.</p>
<p align="center">
  <a href="https://github.com/abjelosevic88/pocket-homelab-sign/actions"><img src="https://github.com/abjelosevic88/pocket-homelab-sign/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://github.com/abjelosevic88/pocket-homelab-sign/pkgs/container/pocket-homelab-sign"><img src="https://img.shields.io/badge/ghcr.io-amd64%20%7C%20arm64%20%7C%20armv7-blue" alt="image"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-green" alt="MIT"></a>
</p>

---

<p align="center"><img src="docs/screenshots/desktop-overview.png" width="900" alt="The overview: what waits for your signature, what waits for others, drafts and what was signed lately"></p>

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/desktop-editor.png" alt="Placing the boxes: who signs where, on the pages themselves"></td>
    <td width="50%"><img src="docs/screenshots/desktop-document.png" alt="One document: who has signed, links, reminders, the history and the signed PDF"></td>
  </tr>
  <tr>
    <td align="center"><sub>Put the boxes on the pages — signature, initials, date, name, text, a tick — each in the colour of the person who fills it in. "Find where to sign" places them for you.</sub></td>
    <td align="center"><sub>Who opened it, who signed, every link, a reminder or a new link with one tap, the whole history and the signed PDF.</sub></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/screenshots/phone-sign.png" alt="Signing on a phone: the boxes to fill in, one after another"></td>
    <td width="50%"><img src="docs/screenshots/phone-overview.png" alt="The overview on a phone"></td>
  </tr>
  <tr>
    <td align="center"><sub>Signing on a phone, no account: agree, then "Next" goes from box to box; draw, type or upload a signature.</sub></td>
    <td align="center"><sub>Made for the phone too: send a PDF from the + button, sign what waits for you.</sub></td>
  </tr>
</table>

## What it does

- **Send for signing**: upload a PDF (or take one from Pocket Documents, Pocket Files or Pocket Invoicing), add the people, put their boxes on the pages, send. Everyone at once, or one after another.
- **People with a part to play**: signs, approves, reads it, or just gets a copy at the end. Optional access code you tell them, or a code emailed to them before they can open it.
- **Signing that works for anyone**: a link that opens on any phone without an account; they agree to sign electronically, "Next" takes them from box to box, a signature is drawn with a finger, typed in a handwriting style or uploaded. They can decline with a reason.
- **Sign it yourself**: fill in and sign a PDF you got, with your saved signature and initials, and keep the signed copy.
- **What waits for you**: documents someone on this box sent you show up under *To sign* — sign in the app, no link needed (and as a task in Pocket Tasks, if you like).
- **Follow-up done for you**: reminders every few days, an expiry date, a push when someone opens, signs or declines; resend, copy or reset a link, fix a mistyped email.
- **The signed PDF**: every box stamped into the pages, certificate pages with who signed when, from where, how they were identified and the whole history, and a digital seal (a certification signature) so a PDF reader shows whether anything changed since. Your own certificate can be uploaded.
- **Check a PDF**: drop a file to see whether it is exactly a document signed here.
- **Templates**: a PDF with its boxes and roles ready ("Tenant", "Client"); send it to one person or to many (each gets their own copy), or switch on a public link anyone can open to fill in and sign.
- **AI that helps, never decides**: a plain-language summary (who, money, dates, duties, what to watch out for), "explain this to me" before you sign, the boxes placed for you, a friendly invitation written for you — Pocket AI or your own OpenAI-compatible key.
- **Everyone their own**: each person has their own documents, signatures, settings and connections; admins see no one else's.
- **Export and import** as JSON (idempotent, with the PDFs), CSV, a whole-database backup for admins.

## Run it

```sh
docker run -d --name pocket-sign -p 8080:8080 -v ./data:/data \
  -e BASE_URL=https://sign.example.com -e SECURE_COOKIES=true \
  ghcr.io/abjelosevic88/pocket-homelab-sign:latest
```

or `docker compose up -d` with [docker-compose.yml](docker-compose.yml). Open it, create the first account and upload a PDF. To send emails, choose Pocket Mail or your own email server under Settings → Email (or copy the links and share them yourself). People outside your network need to reach the signing pages: set `PUBLIC_PORT` to start a second listener with only those pages and publish just that one — see [docs/reverse-proxy.md](docs/reverse-proxy.md). All options: [docs/configuration.md](docs/configuration.md). API: [docs/api.md](docs/api.md). Back up the whole data folder (the PDFs and keys live next to the database): [docs/backup.md](docs/backup.md).

## With Pocket Core

Set `CORE_URL` and `CORE_REGISTRATION_KEY` and Sign joins the box: people sign in with Pocket Core, and through app links each person's documents reach their own Pocket apps with nothing to paste:

| App | What Sign does there | Scopes |
|---|---|---|
| Pocket Contacts | pick the people who sign | `contacts:read` |
| Pocket Mail | sends the invitations, reminders and the signed PDF from your own mailbox | `mail:send` |
| Pocket Documents | start from a PDF in your archive; file the signed PDF there | `documents:read`, `documents:write` |
| Pocket Files | start from a PDF in your files; save the signed PDF into a folder | `files:read`, `files:write` |
| Pocket Tasks | "Sign …" when something waits for you (ticked when you sign), a follow-up for what you sent | `tasks:write` |
| Pocket Invoicing | send an invoice for signing (accepting a quote, a delivery note) | `invoices:read` |
| Pocket AI | summaries, explanations, placing boxes, invitation messages; the Ask button on every page | inference |

Other apps can read your documents (`signing:read`: Pocket AI's "what waits for my signature?" and the morning briefing, Pocket Day's journal) or send them for you (`signing:write`: "Get it signed" in Pocket Invoicing, Pocket AI sending a template). Events on the bus: `sign.sent`, `sign.opened`, `sign.signed`, `sign.completed`, `sign.declined`, `sign.voided`, `sign.expired`, `sign.waiting`. Without Core every connection can be made directly with a URL and a token; the Core-only choices stay visible, greyed out.

Pocket Search and Pocket Hub find Sign on their own, with nothing to set up in either: your documents turn up in Search by their title or who signs them, along with what others on the box sent you to sign and your templates (`!sign lease`, `!contract ana`), and Hub shows a "Signatures" widget with what waits for your signature, what waits on others and what was signed lately. The day's signing (sent, signed, completed, last days to sign) is offered the same way (Pocket Day keeps its own reading through `signing:read` for now). None of these send, remind, cancel or sign anything. The routes are in [docs/api.md](docs/api.md#pocket-search-pocket-day-and-pocket-hub).

## About the signatures

Pocket Sign makes *simple electronic signatures* — the kind DocuSign, Documenso and most e-signature services use for everyday contracts: the evidence is the history (who opened and signed, when, from where, how they were identified) and a sealed PDF that shows any later change. It is not a qualified electronic signature (QES) and does not replace a notary where the law asks for one.

## Develop

```sh
make dev     # API on :8080 with demo data + Vite on :5173
make test    # go vet, go test, tsc
make         # web + binary
```

MIT licensed. PDF work by [pdfcpu](https://github.com/pdfcpu/pdfcpu), [go-pdf/fpdf](https://github.com/go-pdf/fpdf) and [pdfsign](https://github.com/digitorus/pdfsign); pages shown with [PDF.js](https://mozilla.github.io/pdf.js/).
