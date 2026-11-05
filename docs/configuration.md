# Configuration

Environment variables; every one has a default. Personal settings (email, notifications, connected apps, AI, the defaults for new documents) live in the UI per person — the `OPENAI_*`/`NOTIFY_*` values below are copied once into the first admin's settings.

| Variable | Default | What |
|---|---|---|
| `PORT`, `HOST` | `8080`, `0.0.0.0` | Listen address of the app |
| `BASE_URL` | – | Where the app is (links in emails and pushes, the OIDC callback) |
| `PUBLIC_URL` | `BASE_URL` | The address in signing links. People who sign usually have no account and may be outside your network: point this at a host that reaches `PUBLIC_PORT` from the internet |
| `PUBLIC_PORT` | `0` (off) | A second listener that serves **only** the signing pages and their API (`/s/…`, `/t/…`, `/check`, `/api/v1/public/…`, the web assets). Put this one behind a tunnel and keep `PORT` private |
| `MAX_UPLOAD_BYTES` | `41943040` | Largest PDF (40 MB) |
| `DATA_DIR` | `./data` | Database, the PDFs (`files/`), `secret.key` (signing links), the sealing certificate (`seal.key`, `seal.crt`), Core token, backups |
| `DB_PATH` | `$DATA_DIR/pocket-sign.db` | SQLite file |
| `MAX_BODY_BYTES` | `67108864` | Largest JSON request, e.g. an export being imported (64 MB) |
| `TZ` | – | Time zone of deadlines and the dates printed on signed PDFs |
| `AUTH_MODE` | `local` | `local` (accounts), `proxy` (trust `AUTH_PROXY_HEADER`/`AUTH_PROXY_EMAIL_HEADER`), `none` |
| `ADMIN_EMAIL`, `ADMIN_PASSWORD`, `ADMIN_NAME` | – | Seed the first admin while the database is empty |
| `SESSION_TTL`, `SECURE_COOKIES` | `720h`, `false` | Set `SECURE_COOKIES=true` behind HTTPS |
| `OIDC_ISSUER`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`, `OIDC_NAME`, `OIDC_AUTO_CREATE` | – | Sign in with an OpenID Connect provider (not needed with Pocket Core) |
| `NOTIFY_URL`, `NOTIFY_FORMAT` | – | Apprise (`…/notify/key`), ntfy topic URL or JSON webhook; format `apprise`/`ntfy`/`json` |
| `OPENAI_API_KEY`, `OPENAI_MODEL`, `OPENAI_BASE_URL` | – | AI (summaries, placing boxes, invitation notes) without Pocket AI |
| `CORE_URL`, `CORE_REGISTRATION_KEY`, `CORE_APP_URL` | – | Pocket Core |
| `TRUST_PROXY`, `METRICS_ENABLED`, `LOG_LEVEL`, `LOG_FORMAT` | `true`, `true`, `info`, `text` | |
| `DEMO_DATA` | `false` | Seed three months of made-up documents (every state, two templates, a second person who sent you one to sign) into the owner account, for screenshots and trying it out. No email is ever sent and no other app is called in demo mode |

Commands: `pocket-sign backup [-o FILE]`, `pocket-sign reset-password [-email] [-password]`, `pocket-sign version`.

## Email

Each person chooses under Settings → Email how invitations, reminders, codes and the signed PDFs go out:

- **Pocket Mail** — through the person's own mailbox in Pocket Mail (a Pocket Core link, or Direct with a Mail URL and token). The emails land in their Sent folder.
- **My mail server** — their own SMTP server (host, port, user, password, from address, TLS: STARTTLS, TLS or none).
- **Off** — no email; the person copies the signing links and shares them however they like (a message, a chat).

## Other Pocket apps

Connections are made per person under Settings → Connected apps: through Pocket Core (nothing to paste) or directly with the app's URL and an API token.

| App | What Sign does there |
|---|---|
| Pocket Contacts | Suggests the people you send to |
| Pocket Mail | Sends the emails from your mailbox |
| Pocket Documents | Starts a document from a PDF in your archive; files every signed PDF there (tagged `signed`) when you switch that on |
| Pocket Files | Starts from a PDF in your files; saves every signed PDF into a folder (`Signed`) when you switch that on |
| Pocket Tasks | A "Sign: …" task when someone here sends you something to sign (ticked when you sign), and a follow-up task for what you send if you want one |
| Pocket Invoicing | Sends an invoice PDF for signing |

## The digital seal

Every signed PDF is sealed with a certificate (a certification signature: the document may not change any more). On first use the app makes its own certificate (`DATA_DIR/seal.key` + `seal.crt`, RSA 2048, valid 10 years). PDF readers then show "signed, not changed since" with an unknown identity. An admin can upload their own certificate (PKCS#12 / `.p12` with its password) under Settings → Sealing; the name on the seal is the box setting "Name on the seal".
