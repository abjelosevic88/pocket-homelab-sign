# Backup

Everything lives in `DATA_DIR` (one volume):

| Path | What | Back up |
|---|---|---|
| `pocket-sign.db` | the SQLite database (WAL mode) | a consistent copy, not the live file (below) |
| `files/` | every PDF: the originals and the signed ones (content-addressed) | yes |
| `secret.key` | makes the signing links; lose it and the links that are out stop working (new ones can be sent) | yes |
| `seal.key`, `seal.crt` | the box's sealing certificate (or `seal.p12` when an admin uploaded one) | yes, keep private |
| `core.token*` | the Pocket Core registration | optional |
| `backups/` | database copies made by the app | — |

Take a consistent database copy with `pocket-sign backup` (writes `DATA_DIR/backups/pocket-sign-<time>.db` with `VACUUM INTO`) or Settings → Backup & data → Download database (admin), then back up that copy together with `files/` and the key files.

Restore: stop the app, put back `files/` and the key files, replace `pocket-sign.db` (remove `-wal`/`-shm` files), start.

Every person can also export their own data as JSON (`/api/v1/export.json`: documents, templates, people, boxes, history and the PDFs; re-importable) or a CSV with one row per document.
