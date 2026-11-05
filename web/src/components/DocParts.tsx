// Pieces every document list shares: the status pill, the people dots, a row.
import { Link } from 'react-router-dom'
import { ago, fmtDate } from '../lib/format'
import { docStatusLabel, docStatusTone, progressText, recipientStatusLabel, roleLabel, type Tone } from '../lib/status'
import type { DocumentRow, DocStatus, InboxItem, RecipientRow } from '../lib/types'
import { Icon } from './icons'
import { Avatar } from './ui'

const TONE_ICON: Record<Tone, string> = { neutral: 'edit', accent: 'hourglass', ok: 'check-circle', warn: 'clock', bad: 'x-circle' }
const STATUS_ICON: Partial<Record<DocStatus, string>> = { voided: 'ban', expired: 'clock', declined: 'thumbs-down' }

export function Pill({ tone, icon, children }: { tone: Tone; icon?: string; children: React.ReactNode }) {
  return <span className={`pill tone-${tone}`}>{icon && <Icon name={icon} size={12} strokeWidth={2.2} />}{children}</span>
}

export function DocStatusPill({ status }: { status: DocStatus }) {
  const tone = docStatusTone(status)
  return <Pill tone={tone} icon={STATUS_ICON[status] || TONE_ICON[tone]}>{docStatusLabel(status)}</Pill>
}

/** Small avatars with a ring that says how far each person is. */
export function PeopleDots({ people, max = 4 }: { people: RecipientRow[]; max?: number }) {
  const shown = people.slice(0, max)
  return (
    <span className="people-dots" aria-label={people.map(p => `${p.name || p.email}: ${recipientStatusLabel(p)}`).join(', ')}>
      {shown.map(p => (
        <span key={p.id} className={`pd pd-${p.status}`} title={`${p.name || p.email} — ${roleLabel(p.role)}, ${recipientStatusLabel(p).toLowerCase()}`}>
          <Avatar name={p.name} email={p.email} size={22} />
          {p.status === 'done' && <span className="pd-mark"><Icon name="check" size={9} strokeWidth={3} /></span>}
          {p.status === 'declined' && <span className="pd-mark bad"><Icon name="x" size={9} strokeWidth={3} /></span>}
        </span>
      ))}
      {people.length > max && <span className="pd-more">+{people.length - max}</span>}
    </span>
  )
}

export function ProgressBar({ done, total }: { done: number; total: number }) {
  const pct = total ? Math.round((100 * done) / total) : 0
  return <span className="doc-prog" role="progressbar" aria-valuemin={0} aria-valuemax={total} aria-valuenow={done} aria-label={progressText({ done, total })}><span style={{ width: `${pct}%` }} /></span>
}

/** What a row says under the title. */
function rowLine(d: DocumentRow): string {
  switch (d.status) {
    case 'draft': return d.self_sign ? 'Not signed yet — only you sign' : `Not sent yet · changed ${ago(d.updated_at)}`
    case 'pending': return d.next ? `Waiting for ${d.next} · sent ${ago(d.sent_at)}` : `Sent ${ago(d.sent_at)}`
    case 'completed': return `Signed ${fmtDate(d.completed_at)}`
    case 'declined': return `Declined ${fmtDate(d.completed_at)}`
    case 'voided': return `Cancelled ${fmtDate(d.completed_at)}`
    case 'expired': return `Expired ${fmtDate(d.completed_at || d.expires_at)}`
  }
  return ''
}

const DOC_ICON: Record<DocStatus, string> = { draft: 'edit', pending: 'send', completed: 'file-check', declined: 'thumbs-down', voided: 'ban', expired: 'clock' }
export const docIcon = (s: DocStatus) => DOC_ICON[s] || 'file-text'

export function DocRow({ d, to, actions }: { d: DocumentRow; to?: string; actions?: React.ReactNode }) {
  const href = to || (d.kind === 'template' ? `/templates/${d.id}/edit` : `/documents/${d.id}`)
  const people = d.recipients.filter(r => r.role !== 'cc' || d.status === 'completed')
  return (
    <div className={`list-row doc-row st-${d.status}`}>
      <span className={`list-ico doc-ico tone-${docStatusTone(d.status)}`}><Icon name={DOC_ICON[d.status] || 'file-text'} size={16} /></span>
      <Link to={href} className="row-main grow">
        <span className="row-title"><span className="ellipsis">{d.title || 'Untitled'}</span>{d.source && <span className="src-chip" title={`Sent from Pocket ${d.source}`}>{d.source}</span>}</span>
        <span className="muted small ellipsis">{rowLine(d)}</span>
        {d.status === 'pending' && d.progress.total > 0 && <span className="doc-prog-line"><ProgressBar done={d.progress.done} total={d.progress.total} /><span className="muted small tnum">{d.progress.done}/{d.progress.total}</span></span>}
      </Link>
      <span className="row-side">
        {people.length > 0 && <PeopleDots people={people} />}
        <span className="hide-xs"><DocStatusPill status={d.status} /></span>
      </span>
      {actions && <span className="row-actions">{actions}</span>}
    </div>
  )
}

/** Something that waits for MY signature (sent by anyone on this box). */
export function InboxRow({ it }: { it: InboxItem }) {
  const done = it.status === 'done'
  const verb = it.role === 'approver' ? 'Approve' : it.role === 'viewer' ? 'Read' : 'Sign'
  return (
    <div className={`list-row doc-row ${done ? 'is-quiet' : ''}`}>
      <span className={`list-ico doc-ico tone-${done ? 'ok' : 'accent'}`}><Icon name={done ? 'file-check' : 'signature'} size={16} /></span>
      <Link to={`/inbox/${it.recipient_id}`} className="row-main grow">
        <span className="row-title"><span className="ellipsis">{it.title || 'Untitled'}</span></span>
        <span className="muted small ellipsis">
          From {it.sender_name || it.sender_email}
          {done ? ` · you ${it.role === 'approver' ? 'approved' : it.role === 'viewer' ? 'read' : 'signed'} it ${ago(it.done_at)}` : ` · ${ago(it.sent_at)}`}
          {!done && it.expires_at && ` · by ${fmtDate(it.expires_at)}`}
        </span>
      </Link>
      {!done && <Link to={`/inbox/${it.recipient_id}`} className="btn primary sm">{verb}</Link>}
    </div>
  )
}
