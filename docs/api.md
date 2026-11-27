# API

JSON over HTTP at `/api/v1`. Authenticate with the session cookie, a personal token (`Authorization: Bearer psg_…`, Settings → API & shortcuts), a Pocket Core device or user token, or a Pocket Core app-link token. Everything is per person: another person's ids answer 404. Times are RFC 3339 (UTC), days `YYYY-MM-DD`. The full shapes are in [design.md](design.md) (and `web/src/lib/types.ts`).

Document `status`: `draft`, `pending` (sent, waiting for people), `completed` (everyone did their part; the signed PDF exists), `declined`, `voided` (cancelled by the sender), `expired`. People (`recipients`) have a `role` — `signer`, `approver`, `viewer`, `cc` (gets the signed copy only) — and a `status`: `draft`, `waiting` (not their turn yet), `sent`, `opened`, `done`, `declined`.

Boxes (`fields`) sit on a `page` (1-based) at `x, y, w, h`: fractions 0–1 of the page as shown, from the top left. Kinds: `signature`, `initials`, `name`, `email`, `date`, `text`, `checkbox`, `company`, `title`.

## Send a PDF for signing in one call

```sh
curl -s https://sign.example.com/api/v1/documents \
  -H "Authorization: Bearer psg_…" -H "Content-Type: application/json" \
  -d @- <<JSON
{
  "title": "Quote Q-2026-041",
  "pdf_base64": "$(base64 -w0 quote.pdf)",
  "message": "Here is the quote we talked about.",
  "recipients": [{"name": "Mirza Kurtović", "email": "mirza@example.com", "role": "signer"}],
  "auto_fields": true,
  "expires_in_days": 14,
  "send": true
}
JSON
```

`auto_fields` puts a signature and a date box for every signer at the bottom of the last page; send `fields: [{recipient_index, kind, page, x, y, w, h, required, label}]` to place them yourself. Answer: `201 {document, emails: [{recipient_id, sent, error}]}` (without `send`: the draft document). A multipart upload (`file`, optional `title`, `self_sign=1`) makes a draft to finish in the app.

## Documents

| Route | What |
|---|---|
| `GET /overview` | Home screen: `counts`, `to_sign` (waiting for you), `waiting` (sent, not finished), `drafts`, `recent` (finished), `activity` |
| `GET /summary` | The short version for Pocket AI and Pocket Day |
| `GET /documents?status&q&limit&offset` | `{items, total}`; `status` = one state, `ended`, or `all` (templates are not listed here) |
| `POST /documents` | Multipart PDF, or JSON as above |
| `POST /documents/import {app, id \| path, title?, self_sign?}` | Start from a PDF in Pocket Documents (`id`), Pocket Files (`path`) or Pocket Invoicing (`id`) |
| `GET /documents/{id}` | One document: people (with their signing `link` while it waits for them), boxes, `file`, `sealed`, `summary`, `filed` |
| `PUT /documents/{id}` | `title, message, order_mode, expires_at, remind_every, remind_max, certificate, text` (a sent document: only deadline and reminders) |
| `DELETE /documents/{id}` | Not while it waits for people (cancel it first) |
| `PUT /documents/{id}/recipients` | Draft: the whole list `[{id?, name, email, role, role_name, position, access_code?, verify_email, contact_id}]` |
| `PUT /documents/{id}/recipients/{rid}` | Sent: change a not-yet-done person's name or email (new link, emailed again) |
| `POST /documents/{id}/recipients/{rid}/reset` | A new link (the old one stops working) |
| `PUT /documents/{id}/fields` | Draft: the whole list of boxes |
| `POST /documents/{id}/send {message?}` | Send → `{document, emails}` |
| `POST /documents/{id}/remind {recipient_id?}` | Remind everyone whose turn it is (or one person) |
| `POST /documents/{id}/void {reason}` | Cancel; people who had a link are told |
| `POST /documents/{id}/duplicate`, `/save-template` | A new draft / template from it |
| `GET /documents/{id}/pdf`, `/signed.pdf?download=1`, `/certificate.pdf`, `/audit` | The original, the signed PDF, the certificate alone, the history |
| `POST /documents/{id}/file {to: documents \| files, path?}` | Save the signed PDF in Pocket Documents or Pocket Files → `{url}` |
| `POST /documents/{id}/summary`, `/message` | AI: a plain-language summary (kept), an invitation note |
| `POST /ai/fields {document_id, items: [{page, text, x, y, w, h}]}` | AI: where the boxes go, from the words pdf.js read |
| `GET /search?q`, `/day/{date}`, `/stats?months`, `/activity?limit` | Search, one day, numbers per month, recent history |
| `POST /verify` (multipart `file`) | Is this PDF one signed here? `{sha256, match, kind, document}` |

## Templates

| Route | What |
|---|---|
| `GET /templates` | With `roles` (the people to fill in), `uses`, `direct_url` |
| `POST /templates` | Multipart PDF + `title` |
| `POST /templates/{id}/use {title?, message?, people: [{recipient_id, name, email}], send}` | A document from it |
| `POST /templates/{id}/direct {enabled}` | A public link anyone can open to fill in the first person and sign |

## What waits for you

Documents sent to your email by anyone on this box: `GET /inbox` → `{waiting, done}`; `GET /inbox/{rid}` (what the signing page shows), `/inbox/{rid}/pdf`, `POST /inbox/{rid}/opened`, `POST /inbox/{rid}/complete {consent: true, values: [{id, value}]}`, `POST /inbox/{rid}/decline {reason}`, `GET /inbox/{rid}/download`, `POST /inbox/{rid}/explain` (AI, with your own AI settings). Saved signatures: `GET/POST /signatures`, `DELETE /signatures/{id}`, `POST /signatures/{id}/default`.

## Signing pages (no account)

The same calls under `/api/v1/public/sign/{token}` (the token is the end of the signing link): `GET` (locked until `POST …/unlock {code}` when an access code or an emailed code is needed — `POST …/email-code` sends one; the answer `{ticket}` goes in `X-Sign-Ticket`), `GET …/pdf`, `POST …/opened`, `POST …/complete`, `POST …/decline`, `GET …/download`. A template's public link: `GET/POST /api/v1/public/template/{token}`. `POST /api/v1/public/verify`. Rate-limited per address.

## People and the other Pocket apps

`GET /people?q` (people you sent to, your Pocket Contacts, accounts on this box), pickers `GET /links/documents?q`, `/links/files?path&space`, `/links/invoicing?q` → `{connected, items, error?, app_url?}`, `POST /email/test`.

## Pocket Core app links

Offers `signing:read` (`GET /auth/me`, `/overview`, `/summary`, `/documents`, `/documents/{id}`, `/documents/{id}/audit|pdf|signed.pdf|certificate.pdf`, `/templates`, `/inbox`, `/activity`, `/search`, `/stats`, `/day/{date}`) and `signing:write` (`POST /documents`, `POST /documents/{id}/send|remind|void`, `POST /templates/{id}/use`). An app may send, remind or cancel only the documents it made itself (`source` = its slug); everything else answers 403.

Uses Pocket Contacts `contacts:read`, Pocket Mail `mail:send`, Pocket Documents `documents:read documents:write`, Pocket Files `files:read files:write`, Pocket Tasks `tasks:write`, Pocket Invoicing `invoices:read`, and Pocket AI for inference.

Events on the Core bus (each with `user_email`, `document_id`, `title`, `url`): `sign.sent` (`recipients`), `sign.opened`, `sign.signed` (`name`, `email`, `role`, `done`, `total`), `sign.completed` (`signers`, `sha256`, `source`, `source_ref`), `sign.declined` (`reason`), `sign.voided`, `sign.expired`, and `sign.waiting` — for the person asked to sign, when they have an account here (`user_email` is theirs; `sender_name`, `expires_at`).

## Pocket Search, Pocket Day and Pocket Hub

Sign answers three of the routes every Pocket app can offer (`docs/capabilities.md` in Pocket Core), so Pocket Search, Pocket Day and Pocket Hub find it on their own. Each has its own link scope that opens that one route and nothing else; a signed-in person or a personal token can call them too. They only read. Addresses (`url`) are paths in the app: `/documents/{id}` for your own documents, `/templates/{id}/edit` for a template, `/inbox/{recipient}` for something someone sent you (your signing page here, never the public link). Nothing can be captured: a document needs a PDF.

| Route | Scope | What |
|---|---|---|
| `GET /pocket/search?q&limit` | `pocket:search` | `{items}`: your documents and templates as `GET /search` finds them (title, the people it went to, the words in the PDF) and what others on this box sent you, by its title or who sent it. A title that has the words comes first, then a name or an email. Each has `id`, `title`, `snippet` (where it stands and when it was sent: "Waiting for 2 of 3 · sent 3 Nov", "Signed · sent 3 Nov", "To sign by you · from Alice · sent 3 Nov"), `kind` (document, template), `date` and `url`. A query of only signs finds nothing |
| `GET /pocket/day/{date}?tz` | `pocket:day` | `{date, summary, items}`: documents you sent (`kind` sent), each signature, approval, read or refusal of your documents (signed, approved, read, declined), documents everyone signed (completed), what you signed that others sent you, and the documents whose last day to sign it is (due). `summary` is like "Ana signed Lease; 1 document completed". The day is in `tz` when given, else the server's; unlike `/day/{date}` it reads that whole day however long ago it was |
| `GET /pocket/widget` | `pocket:widget` | `{line, metrics, items, url}`: what waits for your signature first, then what you sent that still waits on others (the longest waiting first, `detail` "waiting for Marko · sent 3 days ago"), then what ended in the last 30 days. `line` is "1 to sign, 2 waiting on others" or empty; metrics To sign, Waiting on others, Drafts. Someone with nothing waiting and nothing lately gets an empty answer |

## Settings, data

`GET/PUT /settings`, `GET /settings/system`, `POST /integrations/test {which}` (an app slug, `smtp`, `openai`, `notify`), `POST /notify/test`, `GET/POST/DELETE /tokens`, `GET /backup` (admin), `GET /export.json` (everything of yours, PDFs included), `GET /export.csv` (one row per document), `POST /import` (an export, up to 512 MB; importing the same file twice adds nothing; signed PDFs and audit trails arrive unchanged; documents that were still out for signatures arrive cancelled — their links belonged to the other place). Sealing (admin): `GET/POST/DELETE /seal`. Health: `GET /healthz`, `/readyz`, `/metrics`.

Pocket Move can copy your documents and signatures out and bring them in (`GET /pocket/portable`; link scopes `move:export` / `move:import`). Signed documents come in as records: the signed PDF byte for byte, never signed again.
