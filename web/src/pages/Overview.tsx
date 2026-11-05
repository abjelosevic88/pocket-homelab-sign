// Home: what waits for my signature, what waits for others, drafts, what got signed lately, and what happened.
import { useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { api, V1 } from '../lib/api'
import { useApp } from '../lib/app-context'
import { announceChange, useData } from '../lib/data'
import { ago, plural } from '../lib/format'
import { auditIcon, auditText } from '../lib/audit'
import type { AuditEvent, DocumentRow } from '../lib/types'
import { emailProblems, emailsSent } from '../lib/emails'
import { DocRow, InboxRow } from '../components/DocParts'
import { Icon } from '../components/icons'
import { Card, Loading, errMsg, useToast } from '../components/ui'

export default function Overview() {
  const { overview: o } = useData()
  const { user } = useApp()
  if (!o) return <Loading />
  const c = o.counts
  const nothing = c.draft + c.pending + c.completed + c.declined + c.expired + c.voided + c.templates + c.to_sign === 0
  const first = (user?.name || '').split(' ')[0]
  const signed = o.recent.filter(d => d.status === 'completed')
  const sub = [c.to_sign && `${plural(c.to_sign, 'document')} to sign`, c.pending && `${c.pending} waiting for others`, c.draft && plural(c.draft, 'draft')].filter(Boolean).join(' · ')
  return (
    <div className="stack loose">
      <div className="home-head">
        <div className="grow">
          <h1 className="home-title">{first ? `Hi, ${first}` : 'Overview'}</h1>
          <p className="muted">{nothing ? 'Send a PDF to people to sign, or sign one yourself.' : sub || 'Nothing waits for anyone right now.'}</p>
        </div>
      </div>

      {nothing ? <Welcome /> : <>
        <QuickStart />
        {o.to_sign.length > 0 && (
          <Card title={<span className="row-title-ico"><Icon name="signature" size={16} />Waiting for your signature</span>} flush className="card-hot"
            actions={c.to_sign > o.to_sign.length && <Link to="/documents?status=to_sign" className="btn ghost sm">All {c.to_sign}</Link>}>
            <div className="list">{o.to_sign.map(it => <InboxRow key={it.recipient_id} it={it} />)}</div>
          </Card>
        )}
        {o.waiting.length > 0 && (
          <Card title="Waiting for others" sub="Who still has to sign, and a reminder if it has been a while." flush
            actions={c.pending > o.waiting.length && <Link to="/documents?status=pending" className="btn ghost sm">All {c.pending}</Link>}>
            <div className="list">{o.waiting.map(d => <DocRow key={d.id} d={d} actions={<RemindButton d={d} />} />)}</div>
          </Card>
        )}
        <div className="home-grid">
          <Card title="Drafts" flush actions={c.draft > 0 && <Link to="/documents?status=draft" className="btn ghost sm">All {c.draft}</Link>}>
            {o.drafts.length ? <div className="list">{o.drafts.map(d => <DocRow key={d.id} d={d} />)}</div>
              : <p className="muted pad">No drafts. <Link to="/new">Start a new document</Link>.</p>}
          </Card>
          <Card title="Signed lately" flush actions={c.completed > 0 && <Link to="/documents?status=completed" className="btn ghost sm">All {c.completed}</Link>}>
            {signed.length ? <div className="list">{signed.map(d => <DocRow key={d.id} d={d} />)}</div>
              : <p className="muted pad">Nothing signed in the last weeks.</p>}
          </Card>
        </div>
        {o.activity.length > 0 && <Activity events={o.activity} />}
      </>}
    </div>
  )
}

function RemindButton({ d }: { d: DocumentRow }) {
  const { toast } = useToast()
  const { user } = useApp()
  const id = d.id
  const [state, setState] = useState<'' | 'busy' | 'done'>('')
  const remind = async () => {
    setState('busy')
    try {
      const r = await api.post<{ emails: { recipient_id: number; sent: boolean; error: string }[] }>(`${V1}/documents/${id}/remind`, {})
      const sent = emailsSent(r.emails)
      const failed = emailProblems(r.emails, d.recipients, user?.email || '')[0]
      if (sent) toast(`Reminder sent to ${plural(sent, 'person', 'people')}`)
      else toast(failed ? failed.error : 'Nobody to remind right now', failed ? 'err' : undefined)
      setState('done')
      announceChange()
    } catch (e) { toast(errMsg(e), 'err'); setState('') }
  }
  return (
    <button type="button" className="btn sm" onClick={remind} disabled={state !== ''} title="Email a reminder to whoever still has to sign">
      <Icon name={state === 'done' ? 'check' : 'bell'} size={14} /><span className="hide-xs">{state === 'done' ? 'Reminded' : 'Remind'}</span>
    </button>
  )
}

const CHOICES = [
  { to: '/new', icon: 'send', title: 'Send for signing', text: 'Upload a PDF, show where each person signs, and send them a link.' },
  { to: '/new?self=1', icon: 'signature', title: 'Sign it myself', text: 'Fill in and sign a PDF yourself, then download it signed.' },
  { to: '/templates', icon: 'template', title: 'Use a template', text: 'Send a form you use often — a contract, a consent form — in a few taps.' },
]

function Welcome() {
  return (
    <div className="stack">
      <div className="choice-grid">
        {CHOICES.map(c => (
          <Link key={c.to} to={c.to} className="choice">
            <span className="choice-ico"><Icon name={c.icon} size={22} /></span>
            <b>{c.title}</b>
            <span className="muted small">{c.text}</span>
          </Link>
        ))}
      </div>
      <p className="muted small">People sign from a link on any phone or computer, without an account. You see who opened and who signed, and get the signed PDF with a certificate of who signed when.</p>
    </div>
  )
}

function QuickStart() {
  const navigate = useNavigate()
  return (
    <div className="quick-row">
      {CHOICES.map(c => (
        <button key={c.to} type="button" className="quick" onClick={() => navigate(c.to)}>
          <span className="quick-ico"><Icon name={c.icon} size={15} /></span>{c.title}
        </button>
      ))}
    </div>
  )
}

function Activity({ events }: { events: AuditEvent[] }) {
  return (
    <Card title="What happened" flush>
      <ul className="list act-list">
        {events.map(e => (
          <li key={e.id}>
            <Link to={`/documents/${e.document_id}`} className="list-row act-row">
              <span className={`act-ico act-${e.action}`}><Icon name={auditIcon(e.action)} size={14} /></span>
              <span className="grow row-main">
                <span className="act-text">{auditText(e)}</span>
                <span className="muted small ellipsis">{e.document_title}</span>
              </span>
              <span className="muted small nowrap">{ago(e.at)}</span>
            </Link>
          </li>
        ))}
      </ul>
    </Card>
  )
}
