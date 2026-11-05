// Plain words for statuses and roles, shared by every page.
import type { DocStatus, RecipientStatus, Role } from './types'

export type Tone = 'neutral' | 'accent' | 'ok' | 'warn' | 'bad'

const DOC: Record<DocStatus, [string, Tone]> = {
  draft: ['Draft', 'neutral'],
  pending: ['Waiting for signatures', 'accent'],
  completed: ['Signed', 'ok'],
  declined: ['Declined', 'bad'],
  voided: ['Cancelled', 'warn'],
  expired: ['Expired', 'warn'],
}

export function docStatusLabel(s: DocStatus | string): string { return DOC[s as DocStatus]?.[0] || s }
export function docStatusTone(s: DocStatus | string): Tone { return DOC[s as DocStatus]?.[1] || 'neutral' }

const DONE: Record<Role, string> = { signer: 'Signed', approver: 'Approved', viewer: 'Read it', cc: 'Got a copy' }

export function recipientStatusLabel(r: { role: Role | string; status: RecipientStatus | string }): string {
  switch (r.status) {
    case 'done': return DONE[r.role as Role] || 'Done'
    case 'opened': return 'Opened'
    case 'waiting': return r.role === 'cc' ? 'Gets a copy at the end' : 'Waiting for their turn'
    case 'sent': return 'Sent'
    case 'declined': return 'Declined'
    default: return 'Not sent yet'
  }
}

export function recipientStatusTone(r: { role: Role | string; status: RecipientStatus | string }): Tone {
  switch (r.status) {
    case 'done': return 'ok'
    case 'declined': return 'bad'
    case 'opened': case 'sent': return 'accent'
    default: return 'neutral'
  }
}

const ROLE: Record<Role, string> = { signer: 'Signs', approver: 'Approves', viewer: 'Reads it', cc: 'Gets a copy' }
export function roleLabel(role: Role | string): string { return ROLE[role as Role] || role }

export const ROLE_OPTIONS: { value: Role; label: string; hint: string }[] = [
  { value: 'signer', label: 'Signs', hint: 'Fills in their boxes and signs' },
  { value: 'approver', label: 'Approves', hint: 'Looks it over and presses Approve' },
  { value: 'viewer', label: 'Reads it', hint: 'Has to open and read it' },
  { value: 'cc', label: 'Gets a copy', hint: 'Gets the signed PDF at the end' },
]

/** "1 of 3 signed" */
export function progressText(p: { done: number; total: number }): string {
  if (!p.total) return 'Nobody yet'
  return p.done === p.total ? 'Everyone is done' : `${p.done} of ${p.total} done`
}

export const DOC_FILTERS: { id: string; label: string }[] = [
  { id: 'all', label: 'All' },
  { id: 'pending', label: 'Waiting' },
  { id: 'draft', label: 'Drafts' },
  { id: 'completed', label: 'Signed' },
  { id: 'ended', label: 'Declined, cancelled or expired' },
]
