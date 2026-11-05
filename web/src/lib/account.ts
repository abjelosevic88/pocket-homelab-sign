// The signed-in person, their tokens and their settings (GET /settings).
export interface User { id: number; email: string; name: string; role: 'admin' | 'member'; created_at: string }
export interface APIToken { id: number; user_id: number; name: string; prefix: string; last_used_at: string | null; created_at: string }

export type ConnMode = 'core' | 'direct' | 'off'
export type ConnVia = '' | 'core' | 'direct'
export type AppSlug = 'contacts' | 'mail' | 'documents' | 'files' | 'tasks' | 'invoicing'

type ConnFields = { [K in AppSlug as `${K}_mode`]: ConnMode } & { [K in AppSlug as `${K}_via`]: ConnVia } & { [K in AppSlug as `${K}_detail` | `${K}_url` | `${K}_token` | `${K}_public_url` | `${K}_open_url`]: string } & { [K in AppSlug as `${K}_configured`]: boolean }

export type Settings = ConnFields & {
  core_configured: boolean
  core_registered?: boolean
  title: string; seal_name: string; date_format: string; time_format: string; week_start: number
  default_expiry_days: number; default_remind_every: number; default_order: 'parallel' | 'sequential'; default_certificate: boolean
  copy_me: boolean; sender_name: string
  email_via: 'mail' | 'smtp' | 'none'; mail_from: string
  smtp_host: string; smtp_port: number; smtp_user: string; smtp_password: string; smtp_from: string; smtp_from_name: string
  smtp_tls: 'starttls' | 'tls' | 'none'; smtp_configured: boolean; attach_signed: boolean
  notify_opened: boolean; notify_signed: boolean; notify_completed: boolean; notify_declined: boolean; notify_expired: boolean
  notify_url: string; notify_format: string; notify_configured: boolean
  documents_auto: boolean; documents_tags: string; files_auto: boolean; files_folder: string
  tasks_inbox: boolean; tasks_followup: boolean
  ai_provider: 'auto' | 'pocket' | 'openai'; ai_pocket_model: string; openai_api_key: string; openai_model: string; openai_base_url: string
  setup_complete: boolean; base_url: string; signing_url: string; public_listener: boolean
}
