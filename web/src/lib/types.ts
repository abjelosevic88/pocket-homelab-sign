// API shapes — the contract in docs/design.md.

export type DocStatus = 'draft' | 'pending' | 'completed' | 'declined' | 'voided' | 'expired'
export type DocKind = 'document' | 'template'
export type Role = 'signer' | 'approver' | 'viewer' | 'cc'
export type RecipientStatus = 'draft' | 'waiting' | 'sent' | 'opened' | 'done' | 'declined'
export type FieldKind = 'signature' | 'initials' | 'name' | 'email' | 'date' | 'text' | 'checkbox' | 'company' | 'title'
export type OrderMode = 'parallel' | 'sequential'

export interface PageSize { w: number; h: number }

export interface FileInfo {
  id: number
  name: string
  size: number
  sha256: string
  pages: PageSize[]
}

export interface RecipientRow {
  id: number
  name: string
  email: string
  role: Role
  position: number
  status: RecipientStatus
  done_at: string
  opened_at: string
}

export interface Recipient extends RecipientRow {
  role_name: string
  verify_email: boolean
  has_access_code: boolean
  sent_at: string
  declined_at: string
  decline_reason: string
  reminded_at: string
  reminders: number
  email_error: string
  auth_method: string
  ip: string
  user_agent: string
  contact_id: number | null
  link: string
  has_account: boolean
}

/** What the editor sends for people (PUT /documents/{id}/recipients). */
export interface RecipientInput {
  id?: number
  name: string
  email: string
  role: Role
  role_name?: string
  position: number
  /** absent = keep, '' = remove */
  access_code?: string
  verify_email?: boolean
  contact_id?: number | null
}

export interface Field {
  id: number
  recipient_id: number
  kind: FieldKind
  page: number
  x: number
  y: number
  w: number
  h: number
  required: boolean
  label: string
  value: string
  filled_at: string
}

export type FieldInput = Omit<Field, 'id' | 'filled_at' | 'value'> & { id?: number; value?: string }

export interface Progress { done: number; total: number }

export interface DocumentRow {
  id: number
  kind: DocKind
  title: string
  status: DocStatus
  self_sign: boolean
  created_at: string
  updated_at: string
  sent_at: string
  completed_at: string
  expires_at: string
  page_count: number
  recipients: RecipientRow[]
  progress: Progress
  next: string
  source: string
  source_ref: string
  source_url: string
}

export interface Summary {
  overview: string
  parties: string[]
  money: string[]
  dates: string[]
  duties: string[]
  watch_out: string[]
  made_at: string
  model: string
}

export interface Filed {
  documents: { id: number; url: string } | null
  files: { path: string; url: string } | null
}

export interface Doc extends Omit<DocumentRow, 'recipients'> {
  message: string
  order_mode: OrderMode
  certificate: boolean
  remind_every: number
  remind_max: number
  void_reason: string
  template_id: number | null
  file: FileInfo
  sealed: FileInfo | null
  recipients: Recipient[]
  fields: Field[]
  summary: Summary | null
  filed: Filed
  has_text: boolean
  direct_url: string
  uses: number
}

export interface TemplateRole { id: number; role_name: string; role: Role; name: string; email: string }
export interface TemplateRow extends DocumentRow { direct_url: string; uses: number; roles: TemplateRole[] }

export type AuditAction =
  | 'created' | 'sent' | 'emailed' | 'email_failed' | 'opened' | 'code_ok' | 'code_failed' | 'signed' | 'approved'
  | 'viewed' | 'declined' | 'completed' | 'sealed' | 'reminded' | 'voided' | 'expired' | 'link_reset' | 'email_changed'
  | 'downloaded' | 'filed'

export interface AuditEvent {
  id: number
  document_id: number
  document_title: string
  recipient_id: number | null
  action: AuditAction
  actor: string
  ip: string
  user_agent: string
  detail: string
  at: string
}

export interface InboxItem {
  recipient_id: number
  document_id: number
  title: string
  sender_name: string
  sender_email: string
  role: Role
  status: RecipientStatus
  sent_at: string
  expires_at: string
  done_at: string
  page_count: number
}

export interface SavedSignature {
  id: number
  kind: 'signature' | 'initials'
  method: 'draw' | 'type' | 'upload'
  data: string
  typed_text: string
  font: string
  is_default: boolean
  created_at: string
}

export interface SigningField extends Field { mine: boolean; color: number }

export interface SigningView {
  locked: boolean
  needs_code: boolean
  needs_email_code: boolean
  email_hint: string
  document: {
    title: string
    message: string
    status: DocStatus
    order_mode: OrderMode
    expires_at: string
    pages: PageSize[]
    sender: { name: string; email: string }
    app_title: string
  }
  me: { id: number; name: string; email: string; role: Role; status: RecipientStatus; done_at: string }
  recipients: { id: number; name: string; role: Role; status: RecipientStatus; color: number; me: boolean }[]
  fields: SigningField[]
  consent: string
  can_act: boolean
  why_not: string
  download: string
  saved?: { signature: SavedSignature | null; initials: SavedSignature | null }
}

export interface Overview {
  counts: { draft: number; pending: number; completed: number; declined: number; expired: number; voided: number; templates: number; to_sign: number }
  to_sign: InboxItem[]
  waiting: DocumentRow[]
  drafts: DocumentRow[]
  recent: DocumentRow[]
  activity: AuditEvent[]
}

export interface Person { name: string; email: string; source: 'recent' | 'contacts' | 'box'; contact_id?: number }

export interface PickResult<T> { connected: boolean; items: T[]; error?: string; app_url?: string }
export interface PickedDocument { id: number; title: string; created: string; mime?: string; correspondent?: string }
export interface PickedFile { name: string; path: string; dir: boolean; size: number; modified: string }
export interface PickedInvoice { id: number; number: string; client: string; total: number; currency: string; issued_on: string; status: string }

export interface VerifyResult {
  sha256: string
  match: boolean
  kind: 'signed' | 'original' | ''
  document: { title: string; status: DocStatus; completed_at: string; signers: { name: string; done_at: string; role: Role }[] } | null
  /** The PDF's digital seal: signed = it has one, valid = nothing changed since. */
  seal: { signed: boolean; valid: boolean; name: string; at?: string; error?: string }
}

/** PUT /documents/{id}/recipients/{rid} (change name/email after sending). */
export interface ChangeRecipientResult { recipient: Recipient; emails: { recipient_id: number; sent: boolean; error: string }[] }

/** POST /public/sign/{token}/unlock: `code` alone works when one code is needed; both when both are. */
export interface UnlockInput { code?: string; email_code?: string }

/** GET /public/template/{token} — a template's public link. */
export interface DirectTemplateView { title: string; message: string; sender: { name: string }; role_name: string; pages: PageSize[]; fields: Field[]; app_title: string }

export interface SendResult { document: Doc; emails: { recipient_id: number; sent: boolean; error: string }[] }

export interface Stats {
  months: { month: string; sent: number; completed: number; declined: number }[]
  avg_hours_to_complete: number
  completion_rate: number
}

export interface DetectedField { kind: FieldKind; page: number; x: number; y: number; w: number; h: number; label: string; recipient_index: number }
