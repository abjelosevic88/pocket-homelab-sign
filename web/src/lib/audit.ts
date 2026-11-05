// The history of a document in plain words.
import type { AuditAction, AuditEvent } from './types'

const ICON: Record<AuditAction, string> = {
  created: 'file-plus', sent: 'send', emailed: 'mail', email_failed: 'alert', opened: 'eye', code_ok: 'key', code_failed: 'lock',
  signed: 'signature', approved: 'check-circle', viewed: 'eye', declined: 'thumbs-down', completed: 'file-check', sealed: 'seal',
  reminded: 'bell', voided: 'ban', expired: 'clock', link_reset: 'link', email_changed: 'mail', downloaded: 'download', filed: 'folder',
}

export function auditIcon(a: AuditAction | string): string { return ICON[a as AuditAction] || 'dot' }

/** "Ana Kovač <ana@x.com>" → "Ana Kovač" */
export function actorName(actor: string): string {
  const m = actor.match(/^(.*?)\s*<([^>]+)>$/)
  if (m) return m[1] || m[2]
  return actor || 'Someone'
}

const VERB: Record<AuditAction, string> = {
  created: 'made the document',
  sent: 'sent it for signing',
  emailed: 'Email sent',
  email_failed: 'An email could not be sent',
  opened: 'opened it',
  code_ok: 'entered the right code',
  code_failed: 'entered a wrong code',
  signed: 'signed',
  approved: 'approved it',
  viewed: 'read it',
  declined: 'declined',
  completed: 'Everyone is done',
  sealed: 'The signed PDF was sealed',
  reminded: 'Reminder sent',
  voided: 'cancelled it',
  expired: 'It expired before everyone signed',
  link_reset: 'made a new link',
  email_changed: 'changed the email address',
  downloaded: 'downloaded it',
  filed: 'Saved in another app',
}

// Lines that read without a person in front.
const IMPERSONAL = new Set<AuditAction>(['emailed', 'email_failed', 'completed', 'sealed', 'reminded', 'expired', 'filed'])

/** The detail is already part of the sentence (no need to repeat it under it). */
export function detailInText(a: AuditAction | string): boolean { return IMPERSONAL.has(a as AuditAction) || a === 'declined' }

export function auditText(e: AuditEvent): string {
  const verb = VERB[e.action as AuditAction] || e.action
  if (IMPERSONAL.has(e.action as AuditAction)) return e.detail && e.action !== 'completed' ? `${verb}: ${e.detail}` : verb
  return `${actorName(e.actor)} ${verb}${e.action === 'declined' && e.detail ? ` — “${e.detail}”` : ''}`
}
