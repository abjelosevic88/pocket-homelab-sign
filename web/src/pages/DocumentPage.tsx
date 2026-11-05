// One document: who has signed, links and reminders, the signed PDF, where it was saved, an AI summary and the whole history.
import { useCallback, useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { ApiError, api, V1 } from '../lib/api'
import { useApp } from '../lib/app-context'
import { announceChange, useOnChange } from '../lib/data'
import { emailProblems, emailsSent } from '../lib/emails'
import { actorName, auditIcon, auditText, detailInText } from '../lib/audit'
import { ago, fmtBytes, fmtDate, fmtDateTime, fmtISOTime, plural } from '../lib/format'
import { docStatusLabel, docStatusTone, progressText, recipientStatusLabel, recipientStatusTone, roleLabel } from '../lib/status'
import type { AuditEvent, ChangeRecipientResult, Doc, Recipient, Summary } from '../lib/types'
import { DocStatusPill, Pill, ProgressBar, docIcon } from '../components/DocParts'
import PdfThumb from '../components/pdf/PdfThumb'
import { useCrumb } from '../components/Layout'
import { Icon } from '../components/icons'
import { Select } from '../components/Select'
import { Avatar, Card, Confirm, CopyField, Empty, Field, Loading, type MenuItem, MenuButton, Modal, copyText, errMsg, useToast } from '../components/ui'

const VERB: Record<string, string> = { signer: 'Sign', approver: 'Approve', viewer: 'Read it' }

export default function DocumentPage() {
  const { id } = useParams()
  const navigate = useNavigate()
  const { toast } = useToast()
  const { user } = useApp()
  const [d, setD] = useState<Doc | null>(null)
  const [err, setErr] = useState('')
  const [audit, setAudit] = useState<AuditEvent[] | null>(null)
  const [busy, setBusy] = useState('')
  const [voiding, setVoiding] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const [editTiming, setEditTiming] = useState(false)
  const [changing, setChanging] = useState<Recipient | null>(null)
  const [resetting, setResetting] = useState<Recipient | null>(null)
  useCrumb(d?.title)

  const load = useCallback(() => {
    api.get<Doc>(`${V1}/documents/${id}`).then(x => { setD(x); setErr('') }).catch(e => setErr(e instanceof ApiError && e.status === 404 ? 'not found' : errMsg(e)))
    api.get<AuditEvent[]>(`${V1}/documents/${id}/audit`).then(a => setAudit(a || [])).catch(() => setAudit([]))
  }, [id])
  useEffect(() => { setD(null); setAudit(null); load() }, [load])
  useOnChange(load)
  useEffect(() => { if (d?.kind === 'template') navigate(`/templates/${d.id}/edit`, { replace: true }) }, [d, navigate])

  if (err === 'not found') return <Empty icon="file-text" title="This document is not here">It was deleted, or it belongs to someone else. <Link to="/documents">All documents</Link></Empty>
  if (err) return <div className="callout danger"><Icon name="alert" size={15} /><span>{err}</span></div>
  if (!d) return <Loading />
  if (d.kind === 'template') return null

  const act = async (label: string, fn: () => Promise<unknown>, done?: string) => {
    setBusy(label)
    try { await fn(); if (done) toast(done); announceChange() } catch (e) { toast(errMsg(e), 'err') } finally { setBusy('') }
  }
  const me = (user?.email || '').toLowerCase()
  const mine = d.status === 'pending' ? d.recipients.find(r => r.email.toLowerCase() === me && (r.status === 'sent' || r.status === 'opened') && r.role !== 'cc') : undefined
  const actionable = d.recipients.filter(r => r.role !== 'cc' && (r.status === 'sent' || r.status === 'opened') && r.email.toLowerCase() !== me)
  const pending = d.status === 'pending'
  const ended = d.status === 'declined' || d.status === 'voided' || d.status === 'expired'

  const remind = (rid?: number) => act('remind', async () => {
    const r = await api.post<{ emails: { recipient_id: number; sent: boolean; error: string }[] }>(`${V1}/documents/${d.id}/remind`, rid ? { recipient_id: rid } : {})
    const sent = emailsSent(r.emails)
    const failed = emailProblems(r.emails, d.recipients, me)[0]
    if (sent) toast(`Reminder sent to ${plural(sent, 'person', 'people')}`)
    else if (failed) toast(failed.error, 'err')
    else toast('Nobody to remind right now')
  })
  const duplicate = () => act('dup', async () => { const n = await api.post<Doc>(`${V1}/documents/${d.id}/duplicate`, {}); navigate(`/documents/${n.id}/edit`) }, 'A new draft with the same PDF and people')
  const saveTemplate = () => act('tpl', async () => { const n = await api.post<Doc>(`${V1}/documents/${d.id}/save-template`, { title: d.title }); navigate(`/templates/${n.id}/edit`) }, 'Saved as a template')
  const fileTo = (to: 'documents' | 'files') => act('file-' + to, async () => {
    const r = await api.post<{ url: string }>(`${V1}/documents/${d.id}/file`, { to })
    toast(to === 'documents' ? 'Saved in Pocket Documents' : 'Saved in Pocket Files', 'ok', r.url ? { label: 'Open', run: () => window.open(r.url, '_blank') } : undefined)
  })

  const more: MenuItem[] = [
    ...(d.status !== 'draft' ? [{ label: ended ? 'Send again' : 'Make a copy', icon: 'copy', onSelect: duplicate }] : []),
    { label: 'Save as template', icon: 'template', onSelect: saveTemplate },
    'sep',
    { label: 'Original PDF', icon: 'download', onSelect: () => window.open(`${V1}/documents/${d.id}/pdf`, '_blank') },
    ...(d.status !== 'draft' ? [{ label: 'Certificate only', icon: 'seal', onSelect: () => window.open(`${V1}/documents/${d.id}/certificate.pdf`, '_blank') }] : []),
    ...(pending ? [] : ['sep' as const, { label: 'Delete', icon: 'trash', danger: true, onSelect: () => setDeleting(true) }]),
  ]

  return (
    <div className="stack loose doc-page">
      <div className="detail-head">
        <span className={`detail-ico tone-${docStatusTone(d.status)}`}><Icon name={d.self_sign && d.status === 'draft' ? 'signature' : docIcon(d.status)} size={22} /></span>
        <div className="grow detail-title">
          <h1><span className="ellipsis">{d.title || 'Untitled'}</span></h1>
          <p className="muted small row wrap">
            <DocStatusPill status={d.status} />
            {pending && <span>{progressText(d.progress)}{d.next ? ` · waiting for ${d.next}` : ''}</span>}
            {d.status === 'completed' && <span>{fmtDateTime(d.completed_at)}</span>}
            {d.source && (d.source_url ? <a className="src-chip" href={d.source_url} target="_blank" rel="noreferrer">from Pocket {d.source} <Icon name="external" size={11} /></a> : <span className="src-chip">from Pocket {d.source}</span>)}
          </p>
        </div>
        <div className="row wrap toolbar">
          {d.status === 'draft' && <Link to={`/documents/${d.id}/edit`} className="btn primary"><Icon name="edit" size={15} />{d.self_sign ? 'Continue' : 'Continue editing'}</Link>}
          {d.status === 'draft' && <button type="button" className="btn ghost danger-text" onClick={() => setDeleting(true)}><Icon name="trash" size={15} />Delete</button>}
          {mine && <Link to={`/inbox/${mine.id}`} className="btn primary"><Icon name="signature" size={15} />{VERB[mine.role] || 'Sign'} now</Link>}
          {pending && actionable.length > 0 && <button type="button" className="btn" onClick={() => remind()} disabled={busy === 'remind'}><Icon name="bell" size={15} />Remind</button>}
          {pending && <button type="button" className="btn ghost" onClick={() => setVoiding(true)}><Icon name="ban" size={15} />Cancel it</button>}
          {d.status === 'completed' && d.sealed && <a className="btn primary" href={`${V1}/documents/${d.id}/signed.pdf?download=1`}><Icon name="download" size={15} />Signed PDF</a>}
          {ended && <button type="button" className="btn primary" onClick={duplicate} disabled={busy === 'dup'}><Icon name="copy" size={15} />Send again</button>}
          {d.status !== 'draft' && <MenuButton label="More" items={more} align="right"><Icon name="more" size={18} /></MenuButton>}
        </div>
      </div>

      {d.status === 'declined' && <Declined d={d} />}
      {d.status === 'voided' && <div className="callout warn"><Icon name="ban" size={15} /><div>You cancelled it{d.void_reason ? `: “${d.void_reason}”` : ''}. The links no longer work.</div></div>}
      {d.status === 'completed' && !d.sealed && <div className="callout warn"><Icon name="alert" size={15} /><div className="grow">Everyone signed, but the signed PDF could not be made yet.</div>
        <button type="button" className="btn sm" disabled={busy === 'reseal'} onClick={() => act('reseal', async () => setD(await api.post<Doc>(`${V1}/documents/${d.id}/reseal`, {})), 'The signed PDF is ready')}>{busy === 'reseal' ? 'Making it…' : 'Try again'}</button></div>}
      {d.status === 'expired' && <div className="callout warn"><Icon name="clock" size={15} /><div>It expired on {fmtDate(d.expires_at)} before everyone signed. “Send again” makes a new copy with the same people.</div></div>}

      <div className="doc-cols">
        <div className="stack loose doc-main">
          <People d={d} busy={busy} onRemind={remind} onChange={setChanging} onReset={setResetting} />
          {d.message && <Card title="Your message"><p className="notes" style={{ margin: 0 }}>{d.message}</p></Card>}
          <SummaryCard d={d} onDone={s => setD({ ...d, summary: s })} />
          <History events={audit} />
        </div>
        <div className="stack loose doc-side">
          <Card className="preview-card" flush>
            <a href={`${V1}/documents/${d.id}/${d.sealed ? 'signed.pdf' : 'pdf'}`} target="_blank" rel="noreferrer" className="preview-link" title="Open the PDF">
              <PdfThumb url={`${V1}/documents/${d.id}/${d.sealed ? 'signed.pdf' : 'pdf'}`} width={260} />
            </a>
            <div className="pad stack tight">
              <b className="ellipsis">{d.sealed ? d.sealed.name : d.file.name}</b>
              <span className="muted small">{plural(d.page_count || d.file.pages.length, 'page')} · {fmtBytes(d.sealed ? d.sealed.size : d.file.size)}{d.sealed && d.certificate ? ' · with certificate' : ''}</span>
              <div className="row wrap mt">
                {d.sealed && <a className="btn sm primary" href={`${V1}/documents/${d.id}/signed.pdf?download=1`}><Icon name="download" size={14} />Signed PDF</a>}
                <a className="btn sm" href={`${V1}/documents/${d.id}/pdf`} target="_blank" rel="noreferrer"><Icon name="file-text" size={14} />Original</a>
                {d.status !== 'draft' && <a className="btn sm" href={`${V1}/documents/${d.id}/certificate.pdf`} target="_blank" rel="noreferrer"><Icon name="seal" size={14} />Certificate</a>}
              </div>
            </div>
          </Card>
          <Facts d={d} onEdit={() => setEditTiming(true)} />
          {d.status === 'completed' && <Saved d={d} busy={busy} onFile={fileTo} />}
        </div>
      </div>

      {voiding && <VoidModal d={d} onClose={() => setVoiding(false)} onDone={x => { setVoiding(false); setD(x); announceChange() }} />}
      {deleting && <Confirm title={`Delete “${d.title}”?`} confirmLabel="Delete"
        message={d.status === 'completed' ? 'The signed PDF and its history are deleted here too. Download it first if you need it.' : 'The document and its history are deleted.'}
        onCancel={() => setDeleting(false)} onConfirm={() => { setDeleting(false); act('del', async () => { await api.del(`${V1}/documents/${d.id}`); navigate('/documents') }, 'Deleted') }} />}
      {editTiming && <TimingModal d={d} onClose={() => setEditTiming(false)} onDone={x => { setEditTiming(false); setD(x) }} />}
      {changing && <ChangeEmail d={d} r={changing} onClose={() => setChanging(null)} onDone={() => { setChanging(null); load() }} />}
      {resetting && <Confirm title="Make a new link?" danger={false} confirmLabel="New link"
        message={<>The link {resetting.name || resetting.email} has now stops working. Use this if it went to the wrong place. You can copy the new link, or send it with a reminder.</>}
        onCancel={() => setResetting(null)} onConfirm={() => { const r = resetting; setResetting(null); act('reset', () => api.post(`${V1}/documents/${d.id}/recipients/${r.id}/reset`, {}), 'New link made') }} />}
    </div>
  )
}

function Declined({ d }: { d: Doc }) {
  const r = d.recipients.find(x => x.status === 'declined')
  return (
    <div className="callout danger"><Icon name="thumbs-down" size={15} />
      <div><b>{r ? r.name || r.email : 'Someone'} declined</b>{r?.declined_at ? ` on ${fmtDateTime(r.declined_at)}` : ''}.{r?.decline_reason && <> “{r.decline_reason}”</>} The others can no longer sign it.</div>
    </div>
  )
}

function People({ d, busy, onRemind, onChange, onReset }: { d: Doc; busy: string; onRemind: (rid: number) => void; onChange: (r: Recipient) => void; onReset: (r: Recipient) => void }) {
  const { toast } = useToast()
  const pending = d.status === 'pending'
  const seq = d.order_mode === 'sequential'
  const sorted = [...d.recipients].sort((a, b) => a.position - b.position || a.id - b.id)
  if (sorted.length === 0) return <Card title="People"><p className="muted" style={{ margin: 0 }}>{d.self_sign ? 'Only you sign this one.' : 'Nobody yet.'} {d.status === 'draft' && <Link to={`/documents/${d.id}/edit`}>Add people</Link>}</p></Card>
  return (
    <Card title="People" sub={seq ? 'They sign one after another, in this order.' : 'Everyone can sign at the same time.'} flush
      actions={d.progress.total > 0 && <span className="row small muted"><ProgressBar done={d.progress.done} total={d.progress.total} />{d.progress.done}/{d.progress.total}</span>}>
      <ul className="list people-list">
        {sorted.map(r => {
          const canAct = pending && r.role !== 'cc' && r.status !== 'done' && r.status !== 'declined'
          const items: MenuItem[] = canAct ? [
            ...(r.link ? [{ label: 'Copy the link', icon: 'link', onSelect: async () => toast(await copyText(r.link) ? 'Link copied — share it any way you like' : 'Could not copy') }] : []),
            ...(r.status !== 'waiting' ? [{ label: 'Send a reminder', icon: 'bell', onSelect: () => onRemind(r.id) }] : []),
            { label: 'Change name or email', icon: 'mail', onSelect: () => onChange(r) },
            { label: 'Make a new link', icon: 'refresh', onSelect: () => onReset(r) },
          ] : []
          return (
            <li key={r.id} className="list-row person-row">
              {seq && <span className="person-pos tnum">{r.position}</span>}
              <Avatar name={r.name} email={r.email} size={32} />
              <div className="grow row-main">
                <span className="row-title"><span className="ellipsis">{r.name || r.email}</span>{r.has_account && <span className="src-chip" title="Has an account here: it also shows under To sign">here</span>}</span>
                <span className="muted small ellipsis">{r.name ? `${r.email} · ` : ''}{roleLabel(r.role)}{r.role_name ? ` · ${r.role_name}` : ''}</span>
                <span className="muted small person-when">{personWhen(r)}</span>
                {r.email_error && <span className="bad small"><Icon name="alert" size={12} /> The email did not go out: {r.email_error}</span>}
              </div>
              <div className="person-side">
                <Pill tone={recipientStatusTone(r)}>{recipientStatusLabel(r)}</Pill>
                {canAct && r.link && <CopyLink link={r.link} />}
                {items.length > 0 && <MenuButton label={`More for ${r.name || r.email}`} items={items} align="right" className="btn ghost icon-only sm"><Icon name="more" size={16} /></MenuButton>}
              </div>
              {busy === `r${r.id}` && <span className="spinner" />}
            </li>
          )
        })}
      </ul>
    </Card>
  )
}

function personWhen(r: Recipient): string {
  if (r.status === 'done') return `${r.role === 'approver' ? 'Approved' : r.role === 'viewer' ? 'Read' : r.role === 'cc' ? 'Got the copy' : 'Signed'} ${fmtDateTime(r.done_at)}${r.auth_method === 'account' ? ' · signed in here' : ''}`
  if (r.status === 'declined') return `Declined ${fmtDateTime(r.declined_at)}`
  if (r.status === 'opened') return `Opened ${ago(r.opened_at)}${r.reminders ? ` · reminded ${plural(r.reminders, 'time')}` : ''}`
  if (r.status === 'sent') return `Sent ${ago(r.sent_at)}${r.reminders ? ` · reminded ${plural(r.reminders, 'time')}` : ''} · not opened yet`
  if (r.status === 'waiting') return r.role === 'cc' ? 'Gets the signed PDF at the end' : 'Gets the link when it is their turn'
  return ''
}

function CopyLink({ link }: { link: string }) {
  const { toast } = useToast()
  const [done, setDone] = useState(false)
  return (
    <button type="button" className="btn ghost sm hide-xs" title={link} onClick={async () => { if (await copyText(link)) { setDone(true); toast('Link copied — share it any way you like'); setTimeout(() => setDone(false), 1500) } }}>
      <Icon name={done ? 'check' : 'link'} size={14} />Link
    </button>
  )
}

function Facts({ d, onEdit }: { d: Doc; onEdit: () => void }) {
  const rows: [string, React.ReactNode][] = []
  if (d.sent_at) rows.push(['Sent', fmtDateTime(d.sent_at)])
  if (d.status === 'pending' || d.status === 'draft') rows.push(['Signing ends', d.expires_at ? fmtDate(d.expires_at) : 'Never'])
  if (d.status === 'pending' || d.status === 'draft') rows.push(['Reminders', d.remind_every ? `Every ${plural(d.remind_every, 'day')}, at most ${plural(d.remind_max, 'time')}` : 'Off'])
  if (d.status === 'completed') rows.push(['Signed', fmtDateTime(d.completed_at)])
  if (d.recipients.length > 1) rows.push(['Order', d.order_mode === 'sequential' ? 'One after another' : 'All at once'])
  rows.push(['Certificate', d.certificate ? 'Added to the signed PDF' : 'Not added'])
  rows.push(['Created', fmtDateTime(d.created_at)])
  if (d.sealed) rows.push(['Fingerprint', <code key="h" className="hash" title={`SHA-256 of the signed PDF: ${d.sealed.sha256}`}>{d.sealed.sha256.slice(0, 16)}…</code>])
  return (
    <Card title="Details" actions={d.status === 'pending' && <button type="button" className="btn ghost sm" onClick={onEdit}><Icon name="edit" size={14} />Change</button>}>
      <dl className="facts">{rows.map(([k, v]) => <div key={k}><dt>{k}</dt><dd>{v}</dd></div>)}</dl>
      {d.sealed && <p className="muted small mt">Anyone can check a copy is the real one at <Link to="/check">Check a PDF</Link>.</p>}
    </Card>
  )
}

function Saved({ d, busy, onFile }: { d: Doc; busy: string; onFile: (to: 'documents' | 'files') => void }) {
  const { settings } = useApp()
  const docsOn = !!settings?.documents_configured, filesOn = !!settings?.files_configured
  return (
    <Card title="Keep it" sub="Save the signed PDF in your other Pocket apps.">
      <div className="app-lines">
        <div className={`app-line ${docsOn ? '' : 'is-off'}`}>
          <span className="list-ico"><Icon name="archive" size={16} /></span>
          <div className="app-line-body grow">
            <div className="app-line-main"><b>Pocket Documents</b>
              {d.filed.documents ? <a className="app-link small" href={d.filed.documents.url} target="_blank" rel="noreferrer">Saved <Icon name="external" size={12} /></a>
                : <button type="button" className="btn sm" disabled={!docsOn || busy === 'file-documents'} onClick={() => onFile('documents')}>{busy === 'file-documents' ? 'Saving…' : 'Save there'}</button>}
            </div>
            {!docsOn && <span className="muted small app-line-why">Not connected — <Link to="/settings/apps">Connected apps</Link></span>}
          </div>
        </div>
        <div className={`app-line ${filesOn ? '' : 'is-off'}`}>
          <span className="list-ico"><Icon name="folder" size={16} /></span>
          <div className="app-line-body grow">
            <div className="app-line-main"><b>Pocket Files</b>
              {d.filed.files ? <a className="app-link small" href={d.filed.files.url} target="_blank" rel="noreferrer" title={d.filed.files.path}>{d.filed.files.path || 'Saved'} <Icon name="external" size={12} /></a>
                : <button type="button" className="btn sm" disabled={!filesOn || busy === 'file-files'} onClick={() => onFile('files')}>{busy === 'file-files' ? 'Saving…' : `Save in ${settings?.files_folder || 'Signed'}`}</button>}
            </div>
            {!filesOn && <span className="muted small app-line-why">Not connected — <Link to="/settings/apps">Connected apps</Link></span>}
          </div>
        </div>
      </div>
    </Card>
  )
}

const SUM_SECTIONS: [keyof Summary, string, string][] = [['parties', 'Who', 'users'], ['money', 'Money', 'wallet'], ['dates', 'Dates', 'calendar'], ['duties', 'What each side agrees to', 'check-square'], ['watch_out', 'Worth a second look', 'alert']]

export function SummaryView({ s }: { s: Summary }) {
  return (
    <div className="summary">
      {s.overview && <p className="sum-overview">{s.overview}</p>}
      {SUM_SECTIONS.map(([k, label, icon]) => {
        const list = s[k] as string[]
        if (!list?.length) return null
        return (
          <div key={k} className={`sum-sec ${k === 'watch_out' ? 'sum-warn' : ''}`}>
            <h4><Icon name={icon} size={14} />{label}</h4>
            <ul>{list.map((x, i) => <li key={i}>{x}</li>)}</ul>
          </div>
        )
      })}
    </div>
  )
}

function SummaryCard({ d, onDone }: { d: Doc; onDone: (s: Summary) => void }) {
  const { toast } = useToast()
  const [busy, setBusy] = useState(false)
  const [ai, setAi] = useState<{ ready: boolean; detail: string } | null>(null)
  useEffect(() => { api.get<{ ready: boolean; detail: string }>(`${V1}/ai/status`).then(setAi).catch(() => setAi({ ready: false, detail: '' })) }, [])
  const run = async () => {
    setBusy(true)
    try { onDone(await api.post<Summary>(`${V1}/documents/${d.id}/summary`, {})) } catch (e) { toast(errMsg(e), 'err') } finally { setBusy(false) }
  }
  const can = !!ai?.ready && d.has_text
  return (
    <Card title={<span className="row-title-ico"><Icon name="sparkles" size={15} />What it says</span>}
      sub={d.summary ? `Summary by AI${d.summary.made_at ? `, ${ago(d.summary.made_at)}` : ''} — check the PDF for anything that matters.` : 'A short summary in plain words: who, money, dates, what each side agrees to.'}
      actions={<button type="button" className="btn sm" onClick={run} disabled={!can || busy} title={!ai?.ready ? 'No AI connected (Settings → AI)' : !d.has_text ? 'Open the document in the editor once so its words can be read' : undefined}>
        <Icon name="sparkles" size={14} />{busy ? 'Reading…' : d.summary ? 'Again' : 'Summarize'}</button>}>
      {d.summary ? <SummaryView s={d.summary} />
        : ai && !ai.ready ? <p className="muted small" style={{ margin: 0 }}>No AI is connected{ai.detail ? ` (${ai.detail})` : ''}. <Link to="/settings/ai">Settings → AI</Link></p>
        : !d.has_text ? <p className="muted small" style={{ margin: 0 }}>The words of this PDF have not been read yet{d.status === 'draft' ? ' — open it in the editor once.' : '. It may be a scan without text.'}</p>
        : <p className="muted small" style={{ margin: 0 }}>Not summarized yet.</p>}
    </Card>
  )
}

function History({ events }: { events: AuditEvent[] | null }) {
  if (!events) return <Card title="History"><Loading /></Card>
  const days: [string, AuditEvent[]][] = []
  for (const e of [...events].sort((a, b) => b.at.localeCompare(a.at))) {
    const day = fmtDate(e.at)
    if (days.length && days[days.length - 1][0] === day) days[days.length - 1][1].push(e)
    else days.push([day, [e]])
  }
  return (
    <Card title="History" sub="Everything that happened; the same lines are printed on the certificate.">
      {events.length === 0 ? <p className="muted" style={{ margin: 0 }}>Nothing yet.</p> : (
        <ol className="timeline">
          {days.map(([day, list]) => (
            <li key={day}>
              <div className="tl-day">{day}</div>
              <ol className="timeline">
                {list.map(e => (
                  <li key={e.id} className={`tl-item act-${e.action}`}>
                    <span className="tl-dot" />
                    <span className={`act-ico act-${e.action}`}><Icon name={auditIcon(e.action)} size={13} /></span>
                    <div className="grow">
                      <div className="tl-text">{auditText(e)}</div>
                      <div className="tl-meta muted small">
                        <span>{fmtISOTime(e.at)}</span>
                        {e.detail && !detailInText(e.action) && <span>· {e.detail}</span>}
                        {e.ip && <span title={e.user_agent}>· {e.ip}</span>}
                        {['emailed', 'reminded'].includes(e.action) && e.actor && actorName(e.actor) !== 'Pocket Sign' && <span>· {actorName(e.actor)}</span>}
                      </div>
                    </div>
                  </li>
                ))}
              </ol>
            </li>
          ))}
        </ol>
      )}
    </Card>
  )
}

function VoidModal({ d, onClose, onDone }: { d: Doc; onClose: () => void; onDone: (d: Doc) => void }) {
  const { toast } = useToast()
  const [reason, setReason] = useState('')
  const [busy, setBusy] = useState(false)
  const go = async () => {
    setBusy(true)
    try { onDone(await api.post<Doc>(`${V1}/documents/${d.id}/void`, { reason: reason.trim() })); toast('Cancelled') } catch (e) { toast(errMsg(e), 'err') } finally { setBusy(false) }
  }
  return (
    <Modal title={`Cancel “${d.title}”?`} onClose={onClose} size="sm" footer={<>
      <button type="button" className="btn" onClick={onClose}>Keep it</button>
      <button type="button" className="btn danger" onClick={go} disabled={busy}>{busy ? 'Cancelling…' : 'Cancel it'}</button>
    </>}>
      <div className="stack">
        <p style={{ margin: 0 }}>The links stop working and nobody can sign it any more. People who already had a link get an email that it was cancelled.</p>
        <Field label="Why (optional)" help="Goes into that email and the history."><input value={reason} onChange={e => setReason(e.target.value)} placeholder="We agreed on new terms" autoFocus /></Field>
      </div>
    </Modal>
  )
}

const REMIND = [0, 1, 2, 3, 5, 7, 14].map(n => ({ value: String(n), label: n ? `Every ${n === 1 ? 'day' : `${n} days`}` : 'No reminders' }))

function TimingModal({ d, onClose, onDone }: { d: Doc; onClose: () => void; onDone: (d: Doc) => void }) {
  const { toast } = useToast()
  const [date, setDate] = useState(d.expires_at ? d.expires_at.slice(0, 10) : '')
  const [every, setEvery] = useState(String(d.remind_every))
  const [busy, setBusy] = useState(false)
  const save = async () => {
    setBusy(true)
    try {
      const expires_at = date ? new Date(`${date}T23:59:59`).toISOString() : ''
      onDone(await api.put<Doc>(`${V1}/documents/${d.id}`, { expires_at, remind_every: Number(every) }))
      toast('Saved')
    } catch (e) { toast(errMsg(e), 'err') } finally { setBusy(false) }
  }
  return (
    <Modal title="Deadline and reminders" onClose={onClose} size="sm" footer={<>
      <button type="button" className="btn" onClick={onClose}>Cancel</button>
      <button type="button" className="btn primary" onClick={save} disabled={busy}>Save</button>
    </>}>
      <div className="stack">
        <Field label="Signing ends on" help="Empty = the links never expire."><input type="date" value={date} onChange={e => setDate(e.target.value)} min={new Date().toISOString().slice(0, 10)} /></Field>
        <Field group label="Reminder emails" help="To whoever still has to sign; never more than the limit."><Select ariaLabel="Reminders" value={every} onChange={setEvery} options={REMIND} /></Field>
      </div>
    </Modal>
  )
}

function ChangeEmail({ d, r, onClose, onDone }: { d: Doc; r: Recipient; onClose: () => void; onDone: () => void }) {
  const { toast } = useToast()
  const [name, setName] = useState(r.name)
  const [email, setEmail] = useState(r.email)
  const [busy, setBusy] = useState(false)
  const save = async () => {
    setBusy(true)
    try {
      const res = await api.put<ChangeRecipientResult>(`${V1}/documents/${d.id}/recipients/${r.id}`, { name: name.trim(), email: email.trim() })
      const failed = (res?.emails || []).find(e => !e.sent && e.error)
      if (failed) toast(`Changed, but the email did not go out: ${failed.error}. Copy the new link instead.`, 'err')
      else toast(email.trim() !== r.email ? ((res?.emails || []).some(e => e.sent) ? 'Changed — a new link went to the new address' : 'Changed — the old link no longer works') : 'Changed')
      announceChange(); onDone()
    } catch (e) { toast(errMsg(e), 'err') } finally { setBusy(false) }
  }
  return (
    <Modal title="Change name or email" onClose={onClose} size="sm" footer={<>
      <button type="button" className="btn" onClick={onClose}>Cancel</button>
      <button type="button" className="btn primary" onClick={save} disabled={busy || !/^[^\s@]+@[^\s@]+$/.test(email.trim())}>Save</button>
    </>}>
      <div className="stack">
        <Field label="Name"><input value={name} onChange={e => setName(e.target.value)} autoFocus /></Field>
        <Field label="Email" help="A new email address gets a new link; the old link stops working."><input type="email" value={email} onChange={e => setEmail(e.target.value)} /></Field>
        {r.link && <Field group label="Current link"><CopyField value={r.link} /></Field>}
        <p className="muted small" style={{ margin: 0 }}>{docStatusLabel(d.status)} · {roleLabel(r.role)}</p>
      </div>
    </Modal>
  )
}
