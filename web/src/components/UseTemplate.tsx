// Start a document from a template: who is who, then send it or look it over first.
// BulkSend sends one template to many people, each their own copy.
import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { ApiError, api, V1 } from '../lib/api'
import { useApp } from '../lib/app-context'
import { announceChange } from '../lib/data'
import { emailProblems } from '../lib/emails'
import { roleLabel } from '../lib/status'
import type { Doc, TemplateRole, TemplateRow } from '../lib/types'
import PeoplePicker from './PeoplePicker'
import { Select } from './Select'
import { Icon } from './icons'
import { Field, Modal, errMsg, useToast } from './ui'

type P = { name: string; email: string }
const validEmail = (e: string) => /^[^\s@]+@[^\s@]+$/.test(e.trim())
const roleTitle = (r: TemplateRole, i: number) => r.role_name || `${roleLabel(r.role)} (person ${i + 1})`

export function UseTemplate({ t, onClose }: { t: TemplateRow; onClose: () => void }) {
  const { user } = useApp()
  const navigate = useNavigate()
  const { toast } = useToast()
  const [title, setTitle] = useState(t.title)
  const [message, setMessage] = useState('')
  const [people, setPeople] = useState<Record<number, P>>(() => Object.fromEntries(t.roles.map(r => [r.id, { name: r.name, email: r.email }])))
  const [busy, setBusy] = useState<'' | 'send' | 'review'>('')
  const missing = t.roles.find(r => !validEmail(people[r.id]?.email || ''))
  const go = async (send: boolean) => {
    setBusy(send ? 'send' : 'review')
    try {
      const r = await applyTemplate(t.id, { title: title.trim() || t.title, message, send, people: t.roles.map(r => ({ recipient_id: r.id, ...people[r.id] })) })
      announceChange()
      const failed = emailProblems(r.emails, r.document.recipients, user?.email || '')
      if (send && failed.length) toast(`Sent, but ${failed.length === 1 ? 'one email' : `${failed.length} emails`} did not go out: ${failed[0].error}. Copy the link from the document page.`, 'err')
      else toast(send ? 'Sent for signing' : 'Ready to look over')
      onClose()
      navigate(send ? `/documents/${r.document.id}` : `/documents/${r.document.id}/edit`)
    } catch (e) {
      // made but not sent: open it so the problem can be fixed there
      const doc = e instanceof ApiError ? (e.data.document as Doc | undefined) : undefined
      toast(errMsg(e), 'err')
      if (doc?.id) { announceChange(); onClose(); navigate(`/documents/${doc.id}/edit`) }
    } finally { setBusy('') }
  }
  return (
    <Modal title={`Use “${t.title}”`} onClose={onClose} size="lg" footer={<>
      <button type="button" className="btn" onClick={() => go(false)} disabled={!!busy}>{busy === 'review' ? 'Preparing…' : 'Look it over first'}</button>
      <button type="button" className="btn primary" onClick={() => go(true)} disabled={!!busy || !!missing} title={missing ? `Add an email for ${missing.role_name || 'everyone'}` : undefined}>
        <Icon name="send" size={15} />{busy === 'send' ? 'Sending…' : 'Send now'}</button>
    </>}>
      <div className="stack">
        <Field label="Title" help="What the people signing see."><input value={title} onChange={e => setTitle(e.target.value)} /></Field>
        {t.roles.map((r, i) => (
          <Field key={r.id} group label={<>{roleTitle(r, i)} <span className="muted small">· {roleLabel(r.role).toLowerCase()}</span></>}>
            <PeoplePicker name={people[r.id]?.name || ''} email={people[r.id]?.email || ''} autoFocus={i === 0 && !r.email}
              onChange={p => setPeople(x => ({ ...x, [r.id]: { name: p.name, email: p.email } }))} />
          </Field>
        ))}
        <Field label="Message (optional)" help="Goes into the email with the link."><textarea rows={3} value={message} onChange={e => setMessage(e.target.value)} placeholder="Hi, here is the agreement we talked about." /></Field>
      </div>
    </Modal>
  )
}

type UseResult = { document: Doc; emails: { recipient_id: number; sent: boolean; error: string }[] }

/** POST /templates/{id}/use: a draft comes back as the document, a sent one as {document, emails}. */
async function applyTemplate(id: number, body: Record<string, unknown>): Promise<UseResult> {
  const r = await api.post<Doc | UseResult>(`${V1}/templates/${id}/use`, body)
  return 'document' in r && r.document ? r as UseResult : { document: r as Doc, emails: [] }
}

/** "Ana Kovač <ana@x.com>", "Ana Kovač, ana@x.com", "ana@x.com" */
export function parsePeople(text: string): P[] {
  const out: P[] = []
  for (const raw of text.split(/\n|;/)) {
    const line = raw.trim()
    if (!line) continue
    let m = line.match(/^(.*?)\s*<([^>]+)>$/)
    if (m) { out.push({ name: m[1].replace(/^"|"$/g, '').trim(), email: m[2].trim() }); continue }
    m = line.match(/^(.*?)[,\t]\s*(\S+@\S+)$/)
    if (m) { out.push({ name: m[1].trim(), email: m[2].trim() }); continue }
    if (validEmail(line)) out.push({ name: '', email: line })
    else out.push({ name: line, email: '' })
  }
  return out
}

type Result = { p: P; ok: boolean; id?: number; error?: string }

export function BulkSend({ t, onClose }: { t: TemplateRow; onClose: () => void }) {
  const { user } = useApp()
  const navigate = useNavigate()
  const varying = t.roles.filter(r => r.role !== 'cc')
  const [roleId, setRoleId] = useState<number>(() => (varying.find(r => !r.email) || varying[0] || t.roles[0])?.id || 0)
  const [text, setText] = useState('')
  const [fixed, setFixed] = useState<Record<number, P>>(() => Object.fromEntries(t.roles.map(r => [r.id, { name: r.name, email: r.email }])))
  const [message, setMessage] = useState('')
  const [results, setResults] = useState<Result[] | null>(null)
  const [running, setRunning] = useState(false)
  const list = parsePeople(text)
  const bad = list.filter(p => !validEmail(p.email))
  const others = t.roles.filter(r => r.id !== roleId)
  const otherMissing = others.find(r => !validEmail(fixed[r.id]?.email || ''))
  const run = async () => {
    setRunning(true)
    const res: Result[] = []
    setResults([])
    for (const p of list) {
      try {
        const people = t.roles.map(r => ({ recipient_id: r.id, ...(r.id === roleId ? p : fixed[r.id]) }))
        const r = await applyTemplate(t.id, { title: `${t.title} — ${p.name || p.email}`, message, send: true, people })
        const failed = emailProblems(r.emails, r.document.recipients, user?.email || '')[0]
        res.push({ p, ok: true, id: r.document.id, error: failed ? `sent, but the email did not go out: ${failed.error}` : undefined })
      } catch (e) {
        const doc = e instanceof ApiError ? (e.data.document as Doc | undefined) : undefined
        res.push({ p, ok: false, id: doc?.id, error: errMsg(e) })
      }
      setResults([...res])
    }
    setRunning(false)
    announceChange()
  }
  if (results) {
    const ok = results.filter(r => r.ok).length
    return (
      <Modal title="Sending to several people" onClose={onClose} size="lg" footer={<button type="button" className="btn primary" onClick={onClose} disabled={running}>Done</button>}>
        <p className="muted">{running ? `Sending ${results.length + 1} of ${list.length}…` : `${ok} of ${list.length} sent.`}</p>
        <ul className="bulk-results">
          {results.map((r, i) => (
            <li key={i} className={r.ok ? 'ok' : 'bad'}>
              <Icon name={r.ok ? 'check-circle' : 'x-circle'} size={15} />
              <span className="grow ellipsis">{r.p.name || r.p.email} <span className="muted small">{r.p.email}</span></span>
              {r.error && <span className="bad small">{r.error}</span>}
              {r.id && <button type="button" className="link-btn small" onClick={() => { onClose(); navigate(`/documents/${r.id}`) }}>Open</button>}
            </li>
          ))}
        </ul>
      </Modal>
    )
  }
  return (
    <Modal title={`Send “${t.title}” to several people`} onClose={onClose} size="lg" footer={<>
      <button type="button" className="btn" onClick={onClose}>Cancel</button>
      <button type="button" className="btn primary" onClick={run} disabled={list.length === 0 || bad.length > 0 || !!otherMissing}>
        <Icon name="send" size={15} />{list.length ? `Send ${list.length} copies` : 'Send'}</button>
    </>}>
      <div className="stack">
        <p className="muted small">Everyone gets their own copy to sign, with their own link. You can follow each one under Documents.</p>
        {varying.length > 1 && <Field group label="Who changes from copy to copy">
          <Select ariaLabel="Person that changes" value={String(roleId)} onChange={v => setRoleId(Number(v))} options={t.roles.map((r, i) => ({ value: String(r.id), label: roleTitle(r, i) }))} />
        </Field>}
        <Field label="People" help="One per line: Name <email>, or Name, email, or just the email.">
          <textarea rows={6} value={text} onChange={e => setText(e.target.value)} placeholder={'Ana Kovač <ana@example.com>\nMarko Perić, marko@example.com'} className="mono-input" />
        </Field>
        {list.length > 0 && <p className={`small ${bad.length ? 'bad' : 'muted'}`}>{bad.length ? `${bad.length} line${bad.length === 1 ? '' : 's'} without a valid email: ${bad.slice(0, 3).map(p => p.name || '?').join(', ')}` : `${list.length} ${list.length === 1 ? 'person' : 'people'}`}</p>}
        {others.map((r, i) => (
          <Field key={r.id} group label={<>{roleTitle(r, i)} <span className="muted small">· the same on every copy</span></>}>
            <PeoplePicker name={fixed[r.id]?.name || ''} email={fixed[r.id]?.email || ''} onChange={p => setFixed(x => ({ ...x, [r.id]: { name: p.name, email: p.email } }))} />
          </Field>
        ))}
        <Field label="Message (optional)"><textarea rows={2} value={message} onChange={e => setMessage(e.target.value)} /></Field>
      </div>
    </Modal>
  )
}
