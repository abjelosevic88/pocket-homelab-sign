CREATE TABLE users (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  email         TEXT NOT NULL UNIQUE,
  name          TEXT NOT NULL DEFAULT '',
  password_hash TEXT NOT NULL DEFAULT '',
  role          TEXT NOT NULL DEFAULT 'member',
  created_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
  updated_at    TEXT
);

CREATE TABLE sessions (
  id         TEXT PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  expires_at TEXT NOT NULL,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);

CREATE TABLE api_tokens (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name         TEXT NOT NULL DEFAULT '',
  token_hash   TEXT NOT NULL UNIQUE,
  prefix       TEXT NOT NULL DEFAULT '',
  last_used_at TEXT,
  created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);

-- Box-wide settings (title, setup flag); everything else is personal.
CREATE TABLE settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL DEFAULT ''
);

CREATE TABLE user_settings (
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  key     TEXT NOT NULL,
  value   TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (user_id, key)
);

CREATE TABLE cache (
  key        TEXT PRIMARY KEY,
  value      TEXT NOT NULL DEFAULT '',
  fetched_at TEXT NOT NULL
);

-- ---------- Pocket Sign: everything below is per person ----------
--
-- A "document" is one PDF going round for signatures (kind 'document') or a
-- reusable starting point (kind 'template'). Recipients are the people it goes
-- to; fields are the boxes they fill in, placed on the pages. Audit events are
-- the history printed on the signing certificate. Every row carries the
-- OWNER's user_id (who sent it); a recipient who has an account here finds
-- what waits for them by their email, never through user_id.

-- PDFs kept for documents: the original upload and the sealed result. The
-- bytes live in DATA_DIR/files/<sha256[:2]>/<sha256>.pdf (content-addressed,
-- removed once no row points at them).
CREATE TABLE files (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  sha256     TEXT NOT NULL,
  name       TEXT NOT NULL DEFAULT '',          -- file name as uploaded (or made: "<title> - signed.pdf")
  size       INTEGER NOT NULL DEFAULT 0,
  pages      TEXT NOT NULL DEFAULT '[]',        -- JSON [{"w":595.28,"h":841.89}] in points, as the page is shown (rotation applied)
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE INDEX files_user ON files(user_id);
CREATE INDEX files_sha ON files(sha256);

CREATE TABLE documents (
  id             INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id        INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  kind           TEXT NOT NULL DEFAULT 'document',  -- document | template
  title          TEXT NOT NULL DEFAULT '',
  message        TEXT NOT NULL DEFAULT '',          -- the note in the email to the people signing
  file_id        INTEGER NOT NULL REFERENCES files(id),
  sealed_file_id INTEGER REFERENCES files(id),       -- the signed PDF once everyone is done
  status         TEXT NOT NULL DEFAULT 'draft',      -- draft | pending | completed | declined | voided | expired
  order_mode     TEXT NOT NULL DEFAULT 'parallel',   -- parallel (everyone at once) | sequential (one after another, by position)
  self_sign      INTEGER NOT NULL DEFAULT 0,         -- 1 = "sign it myself": the owner is the only signer
  certificate    INTEGER NOT NULL DEFAULT 1,         -- 1 = add the signing certificate page(s) to the signed PDF
  expires_at     TEXT NOT NULL DEFAULT '',           -- RFC 3339; '' = never
  remind_every   INTEGER NOT NULL DEFAULT 0,         -- days between reminder emails, 0 = no reminders
  remind_max     INTEGER NOT NULL DEFAULT 3,
  sent_at        TEXT NOT NULL DEFAULT '',
  completed_at   TEXT NOT NULL DEFAULT '',           -- completed, declined, voided or expired: when it ended
  void_reason    TEXT NOT NULL DEFAULT '',
  template_id    INTEGER,                            -- the template it was made from (no FK: templates may go)
  direct_nonce   TEXT NOT NULL DEFAULT '',           -- templates: '' = no public link; else the link is derived from it
  direct_hash    TEXT NOT NULL DEFAULT '',           -- sha256 of that link's token, to find the template from the link
  uses           INTEGER NOT NULL DEFAULT 0,         -- templates: documents made from it
  text           TEXT NOT NULL DEFAULT '',           -- the PDF's words (pdf.js in the editor), for search and AI
  summary        TEXT NOT NULL DEFAULT '',           -- JSON: the AI summary, '' = none yet
  filed          TEXT NOT NULL DEFAULT '{}',         -- JSON: where the signed PDF was saved {"documents":{"id":1,"url":""},"files":{"path":"","url":""}}
  task_id        INTEGER,                            -- Pocket Tasks: the owner's follow-up task, if any
  source         TEXT NOT NULL DEFAULT '',           -- '' = made here; else the Pocket app slug that made it (a link may change only its own)
  source_ref     TEXT NOT NULL DEFAULT '',           -- that app's own id (an invoice number…)
  source_url     TEXT NOT NULL DEFAULT '',           -- a page in that app
  created_at     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
  updated_at     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE INDEX documents_user ON documents(user_id, kind, status, updated_at);
CREATE INDEX documents_source ON documents(user_id, source, source_ref);
CREATE INDEX documents_direct ON documents(direct_hash) WHERE direct_hash != '';

CREATE TABLE recipients (
  id              INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id         INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,   -- the owner
  document_id     INTEGER NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
  name            TEXT NOT NULL DEFAULT '',
  email           TEXT NOT NULL DEFAULT '',        -- lower case; '' only in templates ("fill in when used")
  role            TEXT NOT NULL DEFAULT 'signer',  -- signer | approver | viewer | cc
  role_name       TEXT NOT NULL DEFAULT '',        -- templates: what this person is ("Tenant", "Client")
  position        INTEGER NOT NULL DEFAULT 1,      -- order when signing one after another
  status          TEXT NOT NULL DEFAULT 'draft',   -- draft | waiting (not their turn) | sent | opened | done | declined
  nonce           TEXT NOT NULL DEFAULT '',        -- the link is HMAC(secret, id:nonce); a new nonce = a new link
  token_hash      TEXT NOT NULL DEFAULT '',        -- sha256 of the link token, to find the recipient from the link
  access_code     TEXT NOT NULL DEFAULT '',        -- bcrypt of a code the owner tells them; '' = none
  verify_email    INTEGER NOT NULL DEFAULT 0,      -- 1 = a code is emailed to them before they can sign
  email_code      TEXT NOT NULL DEFAULT '',        -- sha256 of the emailed code
  email_code_at   TEXT NOT NULL DEFAULT '',
  code_fails      INTEGER NOT NULL DEFAULT 0,
  locked_until    TEXT NOT NULL DEFAULT '',        -- too many wrong codes: no more tries before this time
  sent_at         TEXT NOT NULL DEFAULT '',
  opened_at       TEXT NOT NULL DEFAULT '',
  done_at         TEXT NOT NULL DEFAULT '',
  declined_at     TEXT NOT NULL DEFAULT '',
  decline_reason  TEXT NOT NULL DEFAULT '',
  ip              TEXT NOT NULL DEFAULT '',        -- where they signed from (the certificate)
  user_agent      TEXT NOT NULL DEFAULT '',
  auth_method     TEXT NOT NULL DEFAULT '',        -- link | link+code | link+email | account (signed in here)
  reminded_at     TEXT NOT NULL DEFAULT '',
  reminders       INTEGER NOT NULL DEFAULT 0,
  email_error     TEXT NOT NULL DEFAULT '',        -- the last invitation email that failed, '' = fine
  contact_id      INTEGER,                         -- Pocket Contacts id when picked from there
  task_id         INTEGER,                         -- Pocket Tasks: "Sign …" task of a recipient with an account here
  created_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE INDEX recipients_doc ON recipients(user_id, document_id, position);
CREATE INDEX recipients_email ON recipients(email, status);
CREATE UNIQUE INDEX recipients_token ON recipients(token_hash) WHERE token_hash != '';

-- A box on a page. Coordinates are fractions (0–1) of the page as shown
-- (rotation applied), origin top left, so they do not depend on zoom.
CREATE TABLE fields (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  document_id  INTEGER NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
  recipient_id INTEGER NOT NULL REFERENCES recipients(id) ON DELETE CASCADE,
  kind         TEXT NOT NULL DEFAULT 'signature',  -- signature | initials | name | email | date | text | checkbox | company | title
  page         INTEGER NOT NULL DEFAULT 1,         -- 1-based
  x            REAL NOT NULL DEFAULT 0,
  y            REAL NOT NULL DEFAULT 0,
  w            REAL NOT NULL DEFAULT 0,
  h            REAL NOT NULL DEFAULT 0,
  required     INTEGER NOT NULL DEFAULT 1,
  label        TEXT NOT NULL DEFAULT '',            -- the hint shown in the box ("Address")
  value        TEXT NOT NULL DEFAULT '',            -- filled in: text, "1"/"" for checkboxes, data:image/png;base64,… for signatures and initials
  filled_at    TEXT NOT NULL DEFAULT '',
  created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE INDEX fields_doc ON fields(user_id, document_id, page);
CREATE INDEX fields_recipient ON fields(recipient_id);

-- The history of a document, printed on the signing certificate.
CREATE TABLE audit (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  document_id  INTEGER NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
  recipient_id INTEGER,
  action       TEXT NOT NULL,              -- created sent emailed email_failed opened code_ok code_failed signed approved viewed declined completed sealed reminded voided expired link_reset email_changed downloaded filed
  actor        TEXT NOT NULL DEFAULT '',   -- "Ana Kovač <ana@example.com>", "Pocket Sign" for the app itself
  ip           TEXT NOT NULL DEFAULT '',
  user_agent   TEXT NOT NULL DEFAULT '',
  detail       TEXT NOT NULL DEFAULT '',
  at           TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE INDEX audit_doc ON audit(user_id, document_id, at);
CREATE INDEX audit_user_at ON audit(user_id, at);

-- A person's saved signature and initials.
CREATE TABLE signatures (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  kind        TEXT NOT NULL DEFAULT 'signature',  -- signature | initials
  method      TEXT NOT NULL DEFAULT 'draw',       -- draw | type | upload
  data        TEXT NOT NULL,                      -- data:image/png;base64,…
  typed_text  TEXT NOT NULL DEFAULT '',
  font        TEXT NOT NULL DEFAULT '',
  is_default  INTEGER NOT NULL DEFAULT 0,
  created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE INDEX signatures_user ON signatures(user_id, kind);
