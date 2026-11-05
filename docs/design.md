# Pocket Sign — design

E-signatures for the household: send a PDF to people to sign (contracts,
quotes, consent forms, rental agreements), or sign one yourself. A
self-hosted replacement for Documenso / DocuSeal / DocuSign. One Go binary, one
SQLite file, one volume.

This file is the contract between the Go API and the web app. `docs/api.md` is
the short public reference.

## Words

| UI word | Code | Meaning |
|---|---|---|
| Document | `documents` row, kind `document` | One PDF going round for signatures |
| Template | `documents` row, kind `template` | A reusable PDF with people (roles) and boxes placed |
| Person / recipient | `recipients` row | Someone the document goes to |
| Box / field | `fields` row | A place on a page to sign or fill in |
| History | `audit` rows | Everything that happened, printed on the certificate |
| Signed PDF | `sealed_file_id` | The final PDF: boxes stamped on, certificate pages added, digitally sealed |
| Signing link | `/s/<token>` | What a recipient opens; works without an account |

## Lifecycle

Document `status`:

- `draft` — being prepared; everything can change.
- `pending` — sent; waiting for people. Content is frozen (title, PDF, boxes,
  people). The owner may still: remind, copy/reset a link, change a not-yet-done
  person's name/email, void, change expiry/reminders.
- `completed` — everyone who has to act did; the signed PDF exists.
- `declined` — someone declined (reason kept). Terminal.
- `voided` — the owner cancelled it (reason kept). Terminal.
- `expired` — `expires_at` passed before it was completed. Terminal.

Terminal documents can be duplicated into a new draft ("Send again").

Recipient `role`:

- `signer` — fills in their boxes (needs at least one box; a signature box is
  the norm). Counts for completion.
- `approver` — has no boxes; presses Approve. Counts for completion.
- `viewer` — has to open and read it; presses "I have read it". Counts.
- `cc` — gets the signed PDF at the end. Does not count, never gets a link
  before completion.

Recipient `status`: `draft` → (`waiting` | `sent`) → `opened` → `done` |
`declined`. `waiting` = sequential order, not their turn yet. On completion `cc`
rows become `done` (they were sent the copy).

Order: `parallel` sends to everyone (except cc) at once. `sequential` sends to
the lowest `position` that is not done; the next gets theirs when the previous
is done. Equal positions act together.

Completion: when every signer/approver/viewer is `done` → seal → `completed`
→ email the signed PDF to everyone (signers, approvers, viewers, cc, and the
owner if they want a copy) → events, notifications, filing, tasks.

## Coordinates

Fields store `page` (1-based) and `x, y, w, h` as fractions 0–1 of the page as
pdf.js shows it at rotation 0 of the viewer (i.e. the page's own `/Rotate`
applied), origin top-left. `files.pages` holds `[{w,h}]` in PDF points for the
same orientation, so the web app can lay pages out before pdf.js loads.

The sealer converts to PDF user space, taking `/Rotate` and the crop box
origin into account (internal/pdfseal, with tests for rotated and cropped
pages).

## Tokens and links

- `secret.key` (32 random bytes) in DATA_DIR, created on first start.
- Recipient link token = base64url(HMAC-SHA256(secret, "r:<id>:<nonce>")).
  `token_hash` = hex sha256(token), unique. The owner can always see a link
  (recomputed); "Reset link" makes a new nonce (old link dies).
- Template direct link token = base64url(HMAC-SHA256(secret, "t:<id>:<direct_nonce>")),
  looked up by recomputing over templates with a non-empty nonce (few rows) —
  or a `cache` row `direct:<sha256>` → id.
- Unlock ticket (after an access code / email code): HMAC(secret,
  "k:<rid>:<nonce>:<unix expiry>") → `<rid>.<exp>.<mac>`, 12 h, sent back
  in header `X-Sign-Ticket` (kept in sessionStorage by the page).
- Links use `PUBLIC_URL` when set (a separate listener on `PUBLIC_PORT` serves
  only the signing pages and their API), else `BASE_URL`.

## Sealing (internal/pdfseal)

1. Page sizes: pdfcpu `PageDims` (+ rotation/crop box from the page dict).
2. Overlay PDF made with go-pdf/fpdf (UTF-8 TrueType font embedded — Go
   Regular from golang.org/x/image/font/gofont, so č ć đ š ž work): one page
   per original page, same size; signature/initials = PNG image; text/name/
   email/date/company/title = text fitted to the box (shrink to fit, one line,
   vertical centre); checkbox = a tick drawn with lines.
3. pdfcpu multi-stamp (`PDFMultiWatermarkForReadSeeker`, `scale:1 abs, pos:bl,
   rot:0`, on top) puts overlay page N on page N.
4. Certificate pages (fpdf, A4): document title and id, original SHA-256,
   each person (name, email, role, how they were identified, IP, browser,
   when they opened and signed, their signature image), then the full history.
   Appended with pdfcpu `MergeRaw`. Skipped when `certificate` = 0.
5. Digital seal: github.com/digitorus/pdfsign v0.9.0 (v1 needs Go 1.27),
   certification signature with DocMDP "form filling allowed", SHA-256, an
   RSA-2048 certificate generated per box on first use (DATA_DIR/seal.key +
   seal.crt, CN "Pocket Sign — <host>") — or an admin-uploaded PKCS#12
   (Settings → Sealing). Readers show "signed by Pocket Sign, document not
   changed since" (identity "unknown" unless the certificate is trusted).
6. `files` row for the result (`<title> - signed.pdf`), its sha256 is what
   Verify looks for.

The certificate alone (no document pages) can be downloaded any time as
`/documents/{id}/certificate.pdf` (made on the fly from the history).

## API

All JSON. Owner routes need a session/token; every row is the caller's own
(other people's ids → 404). Times are RFC 3339 UTC.

### Shapes

```jsonc
// FileInfo
{ "id": 3, "name": "NDA.pdf", "size": 48211, "sha256": "…", "pages": [{"w":595.28,"h":841.89}] }

// RecipientRow (in lists)
{ "id": 7, "name": "Ana Kovač", "email": "ana@example.com", "role": "signer", "position": 1,
  "status": "sent", "done_at": "", "opened_at": "" }

// Recipient (owner's full view, in Document)
RecipientRow + { "role_name": "", "verify_email": false, "has_access_code": false, "sent_at": "",
  "declined_at": "", "decline_reason": "", "reminded_at": "", "reminders": 0, "email_error": "",
  "auth_method": "", "ip": "", "user_agent": "", "contact_id": null,
  "link": "https://…/s/…",            // only while pending and the person still has something to do
  "has_account": true }               // their email is a person on this box (they also see it in "To sign")

// Field
{ "id": 11, "recipient_id": 7, "kind": "signature", "page": 1, "x": 0.12, "y": 0.81, "w": 0.3, "h": 0.06,
  "required": true, "label": "", "value": "", "filled_at": "" }

// DocumentRow (lists)
{ "id": 5, "kind": "document", "title": "NDA — Acme", "status": "pending", "self_sign": false,
  "created_at": "", "updated_at": "", "sent_at": "", "completed_at": "", "expires_at": "",
  "page_count": 3, "recipients": [RecipientRow], "progress": {"done": 1, "total": 2},
  "next": "Ana Kovač",                 // who it waits for now ('' when not pending)
  "source": "", "source_ref": "", "source_url": "" }

// Document (one)
DocumentRow + { "message": "", "order_mode": "parallel", "certificate": true, "remind_every": 3,
  "remind_max": 3, "void_reason": "", "template_id": null, "file": FileInfo,
  "sealed": FileInfo | null, "recipients": [Recipient], "fields": [Field],
  "summary": Summary | null, "filed": {"documents": {"id": 1, "url": ""} | null, "files": {"path": "", "url": ""} | null},
  "has_text": true, "direct_url": "" /* templates */, "uses": 0 /* templates */ }

// Summary (AI)
{ "overview": "…", "parties": ["…"], "money": ["…"], "dates": ["…"], "duties": ["…"],
  "watch_out": ["…"], "made_at": "", "model": "" }

// AuditEvent
{ "id": 1, "document_id": 5, "document_title": "…", "recipient_id": 7, "action": "signed",
  "actor": "Ana Kovač <ana@example.com>", "ip": "", "user_agent": "", "detail": "", "at": "" }

// InboxItem (documents waiting for ME, sent by anyone on this box)
{ "recipient_id": 7, "document_id": 5, "title": "…", "sender_name": "…", "sender_email": "…",
  "role": "signer", "status": "sent", "sent_at": "", "expires_at": "", "done_at": "", "page_count": 2 }

// SavedSignature
{ "id": 1, "kind": "signature", "method": "draw", "data": "data:image/png;base64,…",
  "typed_text": "", "font": "", "is_default": true, "created_at": "" }

// SigningView — what the signing page gets (public link or "To sign" in the app)
{ "locked": false,                         // true: needs a code first; only document.title/sender + needs_* are filled
  "needs_code": false, "needs_email_code": false, "email_hint": "a***@example.com",
  "document": { "title": "", "message": "", "status": "pending", "order_mode": "parallel",
                "expires_at": "", "pages": [{"w":0,"h":0}], "sender": {"name": "", "email": ""},
                "app_title": "Pocket Sign" },
  "me": { "id": 7, "name": "", "email": "", "role": "signer", "status": "opened", "done_at": "" },
  "recipients": [{ "id": 7, "name": "", "role": "signer", "status": "", "color": 0, "me": true }],  // others' emails are hidden
  "fields": [Field + { "mine": true, "color": 0 }],   // others' filled values included so later signers see them
  "consent": "I agree to sign this document electronically…",
  "can_act": true,                          // my turn, not done, document pending
  "why_not": "",                            // when !can_act: "Waiting for Ana to sign first", "Already signed", "Cancelled by the sender", "Expired"
  "download": "",                           // the signed PDF once completed
  "saved": { "signature": SavedSignature | null, "initials": SavedSignature | null }  // in-app only
}
```

### Owner routes (`/api/v1`, session/token)

| Method | Path | Body / query → result |
|---|---|---|
| GET | `/overview` | → `{counts: {draft, pending, completed, declined, expired, voided, templates, to_sign}, to_sign: [InboxItem], waiting: [DocumentRow], drafts: [DocumentRow], recent: [DocumentRow], activity: [AuditEvent]}` |
| GET | `/summary` | compact overview for Pocket AI / Day (same keys, lists capped at 10) |
| GET | `/documents` | `?status=draft\|pending\|completed\|declined\|expired\|voided\|ended\|all&q=&limit=&offset=` → `{items: [DocumentRow], total}` (no templates) |
| POST | `/documents` | multipart `file` (PDF ≤ 40 MB) + optional `title`, `self_sign=1` → Document (draft). JSON alternative (links, scripts): `{title, pdf_base64, file_name, message, recipients: [{name,email,role,role_name,position}], fields: [{recipient_index, kind, page, x, y, w, h, required, label}]?, auto_fields: true?, send: false, expires_in_days, remind_every, order_mode, certificate, source_ref, source_url, self_sign}` → 201 Document; with `send: true` → 201 `{document, emails}`, or 422 `{error, document}` when the draft was made but could not go out. `source` = the acting app's slug (link tokens) |
| POST | `/documents/import` | `{app: "documents"\|"files"\|"invoicing", id?, path?, title?, self_sign?}` → Document (draft) from a Pocket app |
| GET | `/documents/{id}` | → Document (also templates) |
| PUT | `/documents/{id}` | partial: `title, message, order_mode, expires_at, remind_every, remind_max, certificate, text` (draft: all; pending: expires_at, remind_*) |
| DELETE | `/documents/{id}` | not while pending (409 "cancel it first") |
| PUT | `/documents/{id}/recipients` | draft: replace all `[{id?, name, email, role, role_name, position, access_code?, verify_email, contact_id}]` (`access_code`: absent = keep, "" = remove) → `[Recipient]` (fields of removed people go too) |
| PUT | `/documents/{id}/recipients/{rid}` | pending, person not done (or draft): `{name, email}` → new link, invitation re-sent when it is their turn → `{recipient: Recipient, emails}` |
| POST | `/documents/{id}/recipients/{rid}/reset` | new link (old one stops working) → Recipient |
| PUT | `/documents/{id}/fields` | draft: replace all `[{id?, recipient_id, kind, page, x, y, w, h, required, label, value?}]` → `[Field]` (`value` only kept for boxes of the owner in self-sign drafts) |
| POST | `/documents/{id}/send` | `{message?}` → `{document: Document, emails: [{recipient_id, sent: bool, error}]}`; validates: ≥1 signer/approver/viewer, every signer has a box, emails valid, unique |
| POST | `/documents/{id}/remind` | `{recipient_id?}` → `{emails: [...]}` |
| POST | `/documents/{id}/void` | `{reason}` → Document |
| POST | `/documents/{id}/duplicate` | → Document (new draft — or template copy — same PDF/people/boxes, no values) |
| POST | `/documents/{id}/reseal` | completed but the signed PDF is missing (sealing failed): make it again → Document |
| POST | `/documents/{id}/save-template` | `{title?}` → Document (kind template) |
| GET | `/documents/{id}/pdf` | original PDF |
| GET | `/documents/{id}/signed.pdf` | the signed PDF (`?download=1` = attachment) |
| GET | `/documents/{id}/certificate.pdf` | the certificate pages alone |
| GET | `/documents/{id}/audit` | → `[AuditEvent]` |
| POST | `/documents/{id}/file` | `{to: "documents"\|"files", path?}` → `{url}` (save the signed PDF in a Pocket app) |
| POST | `/documents/{id}/summary` | AI summary (needs `text`) → Summary |
| POST | `/documents/{id}/message` | AI: a short friendly invitation message → `{message}` |
| POST | `/ai/fields` | `{document_id, items: [{page, text, x, y, w, h}]}` (pdf.js text runs, fractions) → `{fields: [{kind, page, x, y, w, h, label, recipient_index}]}` |
| GET | `/templates` | → `[DocumentRow + {direct_url, uses, roles: [{id, role_name, role, name, email}]}]` |
| POST | `/templates` | multipart `file` + `title` → Document (kind template) |
| POST | `/templates/{id}/use` | `{title?, message?, people: [{recipient_id, name, email, contact_id?}], send: false}` → 201 Document (draft); with `send: true` → 201 `{document, emails}` (422 `{error, document}` when it could not go out) |
| POST | `/templates/{id}/direct` | `{enabled}` → `{direct_url}` (anyone with the link can fill in the first person and sign) |
| GET | `/inbox` | → `{waiting: [InboxItem], done: [InboxItem]}` (documents for my email, from anyone on this box) |
| GET | `/inbox/{rid}` | → SigningView (signed in: no codes) |
| GET | `/inbox/{rid}/pdf` · POST `/inbox/{rid}/opened` · POST `/inbox/{rid}/complete` · POST `/inbox/{rid}/decline` · GET `/inbox/{rid}/download` | same as the public ones |
| POST | `/inbox/{rid}/explain` | AI: plain-language summary for the person about to sign (their own AI settings) → Summary |
| GET | `/signatures` · POST `/signatures` `{kind, method, data, typed_text, font, is_default}` · DELETE `/signatures/{id}` · POST `/signatures/{id}/default` | saved signatures |
| GET | `/people` | `?q=` → `[{name, email, source: "recent"\|"contacts"\|"box", contact_id?}]` |
| GET | `/links/documents` `?q=` · `/links/files` `?path=` · `/links/invoicing` `?q=` | pickers: `{connected, items, error?, app_url?}` |
| GET | `/activity` | `?limit=` → `[AuditEvent]` |
| GET | `/search` | `?q=` → `{documents: [DocumentRow], templates: [DocumentRow]}` |
| GET | `/day/{date}` | → `{date, sent: [DocumentRow], completed: [DocumentRow], signed: [{document_id, title, name, action, at}], signed_by_me: [InboxItem]}` (`action`: signed, approved, viewed, declined) |
| GET | `/stats` | `?months=12` → `{months: [{month, sent, completed, declined}], avg_hours_to_complete, completion_rate}` |
| POST | `/verify` | multipart `file` → VerifyResult |
| GET/PUT | `/settings`, `/settings/system`, users, tokens, backup, `export.json`, `export.csv`, `import`, `integrations/test`, `notify/test`, `ai/status`, `ai/models` | as in every Pocket app |
| POST | `/email/test` | send a test email to myself → `{ok, error}` |
| GET/POST/DELETE | `/seal` (admin) | GET → `{subject, issuer, not_after, uploaded}`; POST multipart `p12` + `password`; DELETE = back to the generated one |

VerifyResult: `{sha256, match: bool, kind: "signed"|"original"|"", document: {title, status, completed_at, signers: [{name, done_at, role}]} | null, seal: {signed, valid, name, at?, error?}}` — `seal` reads the PDF's own digital signature (no trust list: "changed since sealing or not").

### Public routes (no account; also on the PUBLIC_PORT listener)

| Method | Path | |
|---|---|---|
| GET | `/api/v1/public/sign/{token}` | SigningView (`locked` when a code is needed and no valid `X-Sign-Ticket`) |
| GET | `/api/v1/public/sign/{token}/pdf` | the original PDF |
| POST | `/api/v1/public/sign/{token}/unlock` | `{code}` (the access code or the emailed code, whichever is needed); when BOTH are needed `{code, email_code}` → `{ticket}`; wrong → 401 `{error, needs_code, needs_email_code}`; 5 wrong tries → 429, locked 15 min |
| POST | `/api/v1/public/sign/{token}/email-code` | email a 6-digit code (valid 15 min, max one a minute → 429) → `{sent, email_hint}`; 502 when the email could not go out |
| POST | `/api/v1/public/sign/{token}/opened` | mark opened (POST so link previews don't count) |
| POST | `/api/v1/public/sign/{token}/complete` | `{consent: true, values: [{id, value}], save_signature?: false}` → SigningView |
| POST | `/api/v1/public/sign/{token}/decline` | `{reason}` → SigningView |
| GET | `/api/v1/public/sign/{token}/download` | the signed PDF once completed |
| GET | `/api/v1/public/template/{token}` | `{title, message, sender: {name}, role_name, pages, fields, app_title}` for a template's direct link |
| POST | `/api/v1/public/template/{token}` | `{name, email}` → `{token}` → the page goes to `/s/<token>` |
| POST | `/api/v1/public/verify` | multipart `file` → VerifyResult |

Public routes are rate-limited per IP (in memory): 240 requests / 5 min for
the group, 10 template-link starts an hour, 30 checks / 10 min. Pages:
`/s/:token`, `/t/:token`, `/check` (verify). The SPA serves them without
login. Locked links: everything but the view and the unlock routes answers
401 `{error, locked: true}` until `X-Sign-Ticket` is sent.

Filling in (`complete`): only the person's own boxes (another id → 400);
`email` boxes always get their email, `name` boxes their name when left
empty, `date` boxes the day in the owner's date format when left empty;
signatures/initials must be `data:image/…;base64` (PNG or JPEG, re-encoded
as PNG ≤ 1200 px wide); required text boxes must be filled. A template
link's visitor has `auth_method` `direct` and goes first (the document is
one-after-another).

## Email

Per person, `email_via`:

- `mail` — Pocket Mail through the Core link `mail:send` (or Direct): the
  email goes from the person's own mailbox and lands in their Sent folder.
  `POST <mail>/api/v1/send {from?, to, subject, body_html, body_text, attachments}`.
- `smtp` — their own SMTP server (host, port, user, password, from, TLS),
  internal/mailer (copied from Pocket Files).
- `none` — no email; the owner copies links and shares them however they like.

Default: `mail` when Pocket Core is configured, else `none`.

Emails (HTML with one button + plain text, plain language, the app's accent):
invitation, reminder, "your code", completed (signed PDF attached when ≤ 15 MB,
always a download link), declined (to the owner), cancelled (to people who
already had a link), "email changed" (new link). Subjects:
`Please sign: <title>`, `Reminder: <title> is waiting for your signature`,
`Signed: <title>`, `<name> declined <title>`, `Cancelled: <title>`,
`Your code for <title>`.

Every email attempt is in the history (`emailed` / `email_failed`).

## Background (janitor, every minute / ten minutes)

- Reminders: pending documents with `remind_every` > 0: people whose turn it
  is, not done, last email (sent or reminder) older than N days, reminders <
  `remind_max` → reminder email.
- Expiry: `expires_at` passed → `expired`, owner notified, tasks closed.
- Files no row points at → removed from disk (hourly).

## Pocket apps (Core links)

Uses (all start off in Core → Links until the person switches them on):

| App | Scopes | For |
|---|---|---|
| contacts | `contacts:read` | Pick people from your contacts |
| mail | `mail:send` | Send invitations, reminders and the signed PDF from your own mailbox |
| documents | `documents:read`, `documents:write` | Start from a PDF in your archive; file the signed PDF there (auto or by hand) |
| files | `files:read`, `files:write` | Start from a PDF in your files; save the signed PDF into a folder (auto or by hand) |
| tasks | `tasks:write` | A "Sign …" task when someone here sends you a document (ticked when you sign); optional follow-up task for documents you sent |
| invoicing | `invoices:read` | Send an invoice PDF for signing (accepting a quote / a delivery note) |
| inference | | Pocket AI: summaries, plain-language explanations, placing boxes, invitation messages |

Offers:

- `signing:read` — "See your documents for signing": overview, summary,
  lists, one document with its history, the signed PDF, templates, what
  waits for you, a day.
- `signing:write` — "Send documents for signing": create a document from a
  PDF (or a template) and send it, remind, cancel. A link may change only the
  documents that app made (`source` = its slug).

Events (`user_email` = the owner unless said): `sign.sent`, `sign.opened`,
`sign.signed` (one person did their part), `sign.completed`, `sign.declined`,
`sign.voided`, `sign.expired`, `sign.waiting` (user_email = the RECIPIENT, when
someone with an account here gets a document to sign).

## Settings (personal unless marked)

- General: `date_format`, `time_format`, `week_start`, `default_expiry_days`
  (30, 0 = never), `default_remind_every` (3), `default_order` (parallel),
  `default_certificate` (true), `copy_me` (send me the signed PDF too, true),
  `sender_name` ('' = account name).
- Email: `email_via` (mail | smtp | none), `mail_from`, `smtp_host`,
  `smtp_port`, `smtp_user`, `smtp_password`, `smtp_from`, `smtp_from_name`,
  `smtp_tls` (starttls | tls | none), `attach_signed` (true).
- Notifications: `notify_opened` (false), `notify_signed` (true),
  `notify_completed` (true), `notify_declined` (true), `notify_expired`
  (true), `notify_url`, `notify_format`.
- Connected apps (mode/url/token/public_url each): contacts, mail, documents
  (+ `documents_auto` false, `documents_tags` "signed"), files (+ `files_auto`
  false, `files_folder` "Signed"), tasks (+ `tasks_inbox` true,
  `tasks_followup` false), invoicing.
- AI: `ai_provider`, `ai_pocket_model`, `openai_api_key`, `openai_model`,
  `openai_base_url`.
- Box (admin): `title`, `setup_complete`, `seal_name` (name on the digital
  seal, default "Pocket Sign").

## Web

Routes: `/` Overview · `/documents` · `/documents/:id` · `/documents/:id/edit`
· `/new` (upload / pick from a Pocket app / template / sign myself) ·
`/templates` · `/templates/:id/edit` · `/inbox/:rid` (sign in the app) ·
`/check` (verify) · `/settings/:tab?` · public `/s/:token`, `/t/:token`.

Sidebar: "New document" button · Overview · To sign (count) · Documents
(waiting count) · Templates · Check a PDF · then "Waiting for others" list.
