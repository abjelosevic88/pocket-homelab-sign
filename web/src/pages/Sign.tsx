// Signing: what someone sees when they open their link (no account) or a
// document waiting for them in the app. Read it, agree to sign
// electronically, fill in the boxes (the button walks you through them),
// finish. Approvers approve, readers confirm they read it.
import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import type { PDFDocumentProxy } from 'pdfjs-dist'
import { ApiError, V1, api } from '../lib/api'
import type { SavedSignature, SigningField, SigningView, Summary } from '../lib/types'
import { kindInfo, looksLocal, recipientColor, todayAs } from '../lib/fields'
import { fullText } from '../lib/pdf'
import { Loading, Modal, useToast } from '../components/ui'
import { AskButton } from '../components/AskButton'
import PdfPages, { scrollToSpot, type PageGeom } from '../components/pdf/PdfPages'
import FieldValue, { textSize } from '../components/pdf/FieldValue'
import SignatureDialog, { type SignatureResult } from '../components/SignatureDialog'
import { Glyph } from '../components/pdf/glyphs'
import '../styles/editor.css'

type Mode = 'public' | 'inbox'
const TEXTY = new Set(['text', 'name', 'email', 'company', 'title'])

export default function Sign({ mode }: { mode: Mode }) {
  const { token = '', rid = '' } = useParams()
  const base = mode === 'public' ? `${V1}/public/sign/${encodeURIComponent(token)}` : `${V1}/inbox/${encodeURIComponent(rid)}`
  const ticketKey = `psg-ticket:${token}`
  const { toast } = useToast()
  const [ticket, setTicket] = useState(() => (mode === 'public' ? sessionStorage.getItem(ticketKey) || '' : ''))
  const headers = useMemo(() => (ticket ? { 'X-Sign-Ticket': ticket } : undefined), [ticket])
  const [view, setView] = useState<SigningView | null>(null)
  const [error, setError] = useState('')
  const [agreed, setAgreed] = useState(false)
  const [nudge, setNudge] = useState(false)
  const [values, setValues] = useState<Record<number, string>>({})
  const [dialog, setDialog] = useState<SigningField | null>(null)
  const [adopted, setAdopted] = useState<{ signature?: SignatureResult; initials?: SignatureResult }>({})
  const [busy, setBusy] = useState(false)
  const [declining, setDeclining] = useState(false)
  const [finished, setFinished] = useState(false)
  const [current, setCurrent] = useState<number | null>(null)
  const [explain, setExplain] = useState<Summary | 'loading' | null>(null)
  const [aiReady, setAiReady] = useState(false)
  const [local, setLocal] = useState(() => /^(bs|hr|sr|sh|de)\b/i.test(navigator.language))
  const opened = useRef(false)
  const consentRef = useRef<HTMLDivElement>(null)

  const call = useCallback(async <T,>(method: string, path: string, body?: unknown): Promise<T> => {
    const h: Record<string, string> = { ...(headers || {}) }
    if (body !== undefined) h['Content-Type'] = 'application/json'
    const res = await fetch(base + path, { method, headers: h, body: body === undefined ? undefined : JSON.stringify(body), credentials: 'same-origin' })
    let data: Record<string, unknown> = {}
    try { data = await res.json() } catch { /* empty body */ }
    if (!res.ok) throw new ApiError(res.status, (data.error as string) || res.statusText, data)
    return data as T
  }, [base, headers])

  const load = useCallback(async () => {
    try {
      const v = await call<SigningView>('GET', '')
      setView(v)
      setError('')
    } catch (e) {
      const st = (e as ApiError).status
      if ((st === 401 || st === 403) && ticket) { sessionStorage.removeItem(ticketKey); setTicket(''); return }
      setError(st === 404 ? 'This signing link does not work. It may have been replaced by a newer one, or the document was removed — ask the person who sent it.' : (e as Error).message)
    }
  }, [call, ticket, ticketKey])
  useEffect(() => { void load() }, [load])

  useEffect(() => {
    if (mode !== 'inbox') return
    api.get<{ ready: boolean }>(`${V1}/ai/status`).then(s => setAiReady(!!s.ready)).catch(() => {})
  }, [mode])

  const mine = useMemo(() => (view?.fields || []).filter(f => f.mine), [view])
  const myColor = recipientColor(view?.recipients.find(r => r.me)?.color ?? 0)
  const isSigner = view?.me.role === 'signer'
  const needsConsent = !!view && view.can_act && view.me.role !== 'viewer'
  const ok = !needsConsent || agreed

  // start values: what is saved, else name/email/today filled in for them
  useEffect(() => {
    if (!view || view.locked) return
    setValues(prev => {
      const next: Record<number, string> = {}
      for (const f of view.fields) {
        if (!f.mine) continue
        if (f.value) { next[f.id] = f.value; continue }
        if (prev[f.id] !== undefined) { next[f.id] = prev[f.id]!; continue }
        if (f.kind === 'name') next[f.id] = view.me.name
        else if (f.kind === 'email') next[f.id] = view.me.email
        else if (f.kind === 'date') next[f.id] = todayAs(local)
        else next[f.id] = ''
      }
      return next
    })
  }, [view]) // eslint-disable-line react-hooks/exhaustive-deps

  // once the words are known, write today's date the way the document does
  const onPdf = useCallback((pdf: PDFDocumentProxy) => {
    fullText(pdf, 6000).then(t => {
      const l = looksLocal(t)
      if (l === local) return
      setLocal(l)
      setValues(v => {
        const out = { ...v }
        for (const f of mine) if (f.kind === 'date' && !f.value && out[f.id] === todayAs(local)) out[f.id] = todayAs(l)
        return out
      })
    }).catch(() => {})
  }, [mine, local])

  // opened: once, and only by a person (link previews do not POST)
  useEffect(() => {
    if (!view || view.locked || opened.current || !view.can_act) return
    if (view.me.status !== 'sent' && view.me.status !== 'waiting') return
    opened.current = true
    call('POST', '/opened', {}).catch(() => {})
  }, [view, call])

  const todo = mine.filter(f => f.kind !== 'date' && f.required && !filled(f, values[f.id]))
  const toFill = mine.filter(f => f.kind !== 'date')
  const done = toFill.filter(f => filled(f, values[f.id])).length
  const order = (a: SigningField, b: SigningField) => a.page - b.page || a.y - b.y || a.x - b.x
  const nextField = [...todo].sort(order)[0] || null

  const goTo = (f: SigningField) => {
    setCurrent(f.id)
    scrollToSpot(null, f.page, f.y)
    if (TEXTY.has(f.kind)) setTimeout(() => document.querySelector<HTMLInputElement>(`[data-field="${f.id}"] input`)?.focus({ preventScroll: true }), 450)
  }
  const askConsent = () => {
    setNudge(true)
    consentRef.current?.scrollIntoView({ behavior: 'smooth', block: 'center' })
    consentRef.current?.querySelector<HTMLInputElement>('input[type=checkbox]')?.focus({ preventScroll: true })
    setTimeout(() => setNudge(false), 1600)
  }

  const tapBox = (f: SigningField) => {
    if (!view?.can_act) return
    if (!ok) { askConsent(); return }
    setCurrent(f.id)
    if (f.kind === 'signature' || f.kind === 'initials') {
      const k = f.kind
      const a = adopted[k]
      // the second box of the same kind takes the signature already made
      if (a && !values[f.id]) { setValues(v => ({ ...v, [f.id]: a.data })); return }
      setDialog(f)
    } else if (f.kind === 'checkbox') {
      setValues(v => ({ ...v, [f.id]: v[f.id] === '1' ? '' : '1' }))
    }
  }

  const onSigned = async (r: SignatureResult) => {
    const f = dialog
    setDialog(null)
    if (!f) return
    const k = f.kind as 'signature' | 'initials'
    setAdopted(a => ({ ...a, [k]: r }))
    setValues(v => {
      const out = { ...v, [f.id]: r.data }
      // fill every other empty box of the same kind too, and the ones it replaced
      for (const o of mine) if (o.kind === k && o.id !== f.id && (!out[o.id] || out[o.id] === values[f.id])) out[o.id] = r.data
      return out
    })
    if (mode === 'inbox' && r.save) {
      try {
        const s = await api.post<SavedSignature>(`${V1}/signatures`, { kind: k, method: r.method, data: r.data, typed_text: r.typed_text, font: r.font, is_default: true })
        setView(v => v ? { ...v, saved: { signature: v.saved?.signature ?? null, initials: v.saved?.initials ?? null, [k]: s } } : v)
        toast(`Saved your ${k === 'initials' ? 'initials' : 'signature'} for next time`)
      } catch (e) { toast(`Not saved: ${(e as Error).message}`, 'err') }
    }
  }

  const finish = async () => {
    if (!view) return
    if (!ok) { askConsent(); return }
    if (todo.length) { goTo(nextField!); return }
    setBusy(true)
    try {
      const v = await call<SigningView>('POST', '/complete', { consent: true, values: mine.map(f => ({ id: f.id, value: values[f.id] ?? '' })) })
      setView(v)
      setFinished(true)
      window.scrollTo({ top: 0, behavior: 'smooth' })
    } catch (e) { toast((e as Error).message, 'err') } finally { setBusy(false) }
  }

  const decline = async (reason: string) => {
    setBusy(true)
    try {
      const v = await call<SigningView>('POST', '/decline', { reason })
      setView(v)
      setDeclining(false)
      window.scrollTo({ top: 0, behavior: 'smooth' })
    } catch (e) { toast((e as Error).message, 'err') } finally { setBusy(false) }
  }

  const doExplain = async () => {
    setExplain('loading')
    try { setExplain(await api.post<Summary>(`${V1}/inbox/${rid}/explain`, {})) } catch (e) { setExplain(null); toast(`AI: ${(e as Error).message}`, 'err') }
  }

  const download = async (url: string) => {
    if (!headers) {
      const a = document.createElement('a')
      a.href = url
      a.download = `${view?.document.title || 'document'} - signed.pdf`
      a.click()
      return
    }
    try {
      const res = await fetch(url, { headers, credentials: 'same-origin' })
      if (!res.ok) throw new Error(res.statusText)
      const blob = await res.blob()
      const a = document.createElement('a')
      a.href = URL.createObjectURL(blob)
      a.download = `${view?.document.title || 'document'} - signed.pdf`
      a.click()
      setTimeout(() => URL.revokeObjectURL(a.href), 4000)
    } catch (e) { toast(`Download failed: ${(e as Error).message}`, 'err') }
  }

  // ---------- states without the document ----------
  if (error) return <Shell mode={mode} title="Pocket Sign"><div className="sg-card sg-center"><Glyph name="alert" size={22} /><h2>This link does not work</h2><p className="muted">{error}</p></div></Shell>
  if (!view) return <Shell mode={mode} title="Pocket Sign"><div className="sg-center"><Loading /></div></Shell>
  if (view.locked) return (
    <Shell mode={mode} title={view.document.app_title || 'Pocket Sign'} doc={view}>
      <Unlock view={view} call={call} onTicket={t => { sessionStorage.setItem(ticketKey, t); setTicket(t) }} />
    </Shell>
  )

  const d = view.document
  const status = view.me.status
  const ended = d.status !== 'pending'
  const showDone = finished || status === 'done'

  const overlay = (g: PageGeom) => (
    <>
      {view.fields.filter(f => f.page === g.page).map(f => {
        const hPx = f.h * g.height
        const style = { left: `${f.x * 100}%`, top: `${f.y * 100}%`, width: `${f.w * 100}%`, height: `${f.h * 100}%` }
        if (!f.mine || !view.can_act) {
          const v = f.mine ? (values[f.id] || f.value) : f.value
          if (!v) return null
          return <div key={f.id} className="sbox ro" style={style}><FieldValue kind={f.kind} value={v} heightPx={hPx} widthPx={f.w * g.width} /></div>
        }
        const v = values[f.id] ?? ''
        const empty = !filled(f, v)
        const cls = `sbox mine k-${f.kind} ${empty ? 'empty' : 'full'} ${current === f.id ? 'cur' : ''} ${f.required ? 'req' : ''} ${ok ? '' : 'wait'}`
        if (TEXTY.has(f.kind)) {
          return (
            <div key={f.id} className={cls} style={{ ...style, ['--pc' as string]: myColor }} data-field={f.id}>
              <input value={v} disabled={!ok} placeholder={f.label || kindInfo(f.kind).hint} aria-label={f.label || kindInfo(f.kind).label}
                inputMode={f.kind === 'email' ? 'email' : undefined} style={{ fontSize: textSize(hPx) }}
                onFocus={() => setCurrent(f.id)} onPointerDown={() => { if (!ok) askConsent() }}
                onChange={e => { const val = e.target.value; setValues(x => ({ ...x, [f.id]: val })) }} />
            </div>
          )
        }
        if (f.kind === 'date') {
          return <div key={f.id} className={`${cls} k-date`} style={{ ...style, ['--pc' as string]: myColor }} data-field={f.id} title="Filled in for you"><FieldValue kind="text" value={v} heightPx={hPx} widthPx={f.w * g.width} /></div>
        }
        return (
          <button key={f.id} type="button" className={cls} style={{ ...style, ['--pc' as string]: myColor }} data-field={f.id} onClick={() => tapBox(f)}
            aria-label={empty ? `${kindInfo(f.kind).label}: tap to fill in` : `${kindInfo(f.kind).label}: filled in, tap to change`}>
            {empty ? (f.kind === 'checkbox' ? null : <span className="sbox-hint" style={{ fontSize: Math.max(9, Math.min(14, hPx * 0.38)) }}><Glyph name={f.kind === 'initials' ? 'initials' : 'pen'} size={Math.max(10, Math.min(16, hPx * 0.45))} /> {f.label || kindInfo(f.kind).hint}</span>)
              : <FieldValue kind={f.kind} value={v} heightPx={hPx} widthPx={f.w * g.width} />}
          </button>
        )
      })}
    </>
  )

  // ---------- the bottom bar ----------
  let bar: React.ReactNode = null
  if (showDone) {
    bar = null // the done card has the download
  } else if (!view.can_act) {
    bar = view.download
      ? <div className="sg-bar"><span className="grow muted small">Everyone has signed.</span><button type="button" className="btn primary" onClick={() => download(view.download)}><Glyph name="download" size={15} /> Download the signed PDF</button></div>
      : null
  } else if (view.me.role === 'approver') {
    bar = <div className="sg-bar"><span className="grow muted small">{ok ? 'Look it over, then approve.' : 'Tick “I agree” above to approve.'}</span><button type="button" className="btn primary lg" disabled={busy} onClick={finish}><Glyph name="check" size={16} /> {busy ? 'Approving…' : 'Approve'}</button></div>
  } else if (view.me.role === 'viewer') {
    bar = <div className="sg-bar"><span className="grow muted small">Read it through, then confirm.</span><button type="button" className="btn primary lg" disabled={busy} onClick={finish}><Glyph name="eye" size={16} /> {busy ? 'Saving…' : 'I have read it'}</button></div>
  } else if (isSigner) {
    const label = !ok ? 'Start' : nextField ? `Next: ${kindInfo(nextField.kind).label.toLowerCase()}` : busy ? 'Finishing…' : 'Finish'
    bar = (
      <div className="sg-bar">
        <span className="grow sg-progress">
          <span className="sg-progress-bar" aria-hidden="true"><span style={{ width: `${toFill.length ? (done / toFill.length) * 100 : 100}%`, background: myColor }} /></span>
          <span className="muted small">{toFill.length ? `${done} of ${toFill.length} filled in` : 'Nothing to fill in'}</span>
        </span>
        <button type="button" className={`btn primary lg ${!nextField && ok ? 'sg-finish' : ''}`} disabled={busy}
          onClick={() => { if (!ok) askConsent(); else if (nextField) goTo(nextField); else void finish() }}>
          {!ok || nextField ? <Glyph name="down" size={16} /> : <Glyph name="check" size={16} />} {label}
        </button>
      </div>
    )
  }

  return (
    <Shell mode={mode} title={d.app_title || 'Pocket Sign'} doc={view}
      actions={view.can_act && !showDone ? <button type="button" className="btn ghost sm sg-decline" onClick={() => setDeclining(true)}>Decline</button> : null}>
      <div className="sg-col">
        {showDone ? (
          <div className="sg-card sg-done" role="status">
            <span className="sg-done-ico"><Glyph name="check" size={22} strokeWidth={2.4} /></span>
            <div>
              <h2>{view.me.role === 'approver' ? 'Approved' : view.me.role === 'viewer' ? 'Thank you for reading it' : 'Signed — thank you'}</h2>
              <p className="muted">{d.status === 'completed'
                ? <>Everyone has signed. {view.download ? 'Download the signed PDF below; a copy is on its way by email too.' : 'The signed PDF is on its way by email.'}</>
                : <>You will get the signed PDF by email when everyone has signed.</>}</p>
              <div className="sg-done-actions">
                {view.download && <button type="button" className="btn primary" onClick={() => download(view.download)}><Glyph name="download" size={15} /> Download the signed PDF</button>}
                {mode === 'inbox' && <Link to="/" className="btn">Back to Pocket Sign</Link>}
              </div>
            </div>
          </div>
        ) : !view.can_act ? (
          <div className={`sg-card sg-why ${status === 'declined' || d.status === 'voided' || d.status === 'expired' || d.status === 'declined' ? 'bad' : ''}`} role="status">
            <Glyph name={ended ? 'info' : 'flag'} size={20} />
            <div><b>{view.why_not || 'There is nothing for you to do right now.'}</b>{d.status === 'pending' && status === 'waiting' && <p className="muted small">You will get an email when it is your turn.</p>}</div>
          </div>
        ) : (
          <div className={`sg-card sg-intro ${nudge ? 'nudge' : ''}`} ref={consentRef}>
            <p className="sg-from"><b>{d.sender.name || d.sender.email}</b> asks you to {view.me.role === 'approver' ? 'approve' : view.me.role === 'viewer' ? 'read' : 'sign'} <b>{d.title}</b>.</p>
            {d.message && <blockquote className="sg-msg">{d.message}</blockquote>}
            {d.expires_at && <p className="muted small">Please do it by {new Date(d.expires_at).toLocaleDateString(undefined, { day: 'numeric', month: 'long', year: 'numeric' })}.</p>}
            {isSigner && mine.length > 0 && <p className="small sg-how"><span className="ed-dot" style={{ background: myColor }} /> Your boxes are marked in this colour. The button at the bottom takes you through them.</p>}
            {needsConsent && (
              <label className="sg-consent">
                <input type="checkbox" checked={agreed} onChange={e => setAgreed(e.target.checked)} />
                <span>{view.consent || 'I agree to sign this document electronically, and that my electronic signature counts the same as one on paper.'}</span>
              </label>
            )}
            {mode === 'inbox' && aiReady && (
              <button type="button" className="btn ghost sm sg-explain" disabled={explain === 'loading'} onClick={doExplain}>
                <Glyph name="sparkle" size={14} /> {explain === 'loading' ? 'Reading it…' : 'Explain this document'}
              </button>
            )}
          </div>
        )}

        <PdfPages url={`${base}/pdf`} headers={headers} pages={d.pages} maxWidth={900} gutter={8} onLoaded={onPdf} overlay={overlay} className="sg-pages" />
        <p className="sg-foot muted small">
          {view.recipients.length > 1 && <>With {view.recipients.filter(r => !r.me).map(r => r.name).join(', ')}. </>}
          Signed with Pocket Sign: every step is recorded and the signed PDF is sealed so any change shows.
        </p>
      </div>

      {bar}

      {dialog && (
        <SignatureDialog kind={dialog.kind === 'initials' ? 'initials' : 'signature'} name={view.me.name}
          saved={mode === 'inbox' ? (dialog.kind === 'initials' ? view.saved?.initials : view.saved?.signature) ?? null : null}
          allowSave={mode === 'inbox'} onDone={r => { void onSigned(r) }} onClose={() => setDialog(null)} />
      )}
      {declining && <DeclineDialog busy={busy} onClose={() => setDeclining(false)} onDecline={decline} sender={d.sender.name || d.sender.email} />}
      {explain && explain !== 'loading' && <ExplainDialog s={explain} onClose={() => setExplain(null)} />}
    </Shell>
  )
}

function filled(f: SigningField, v: string | undefined): boolean {
  if (f.kind === 'checkbox') return v === '1'
  return !!v && v.trim() !== ''
}

// ---------- the frame ----------

function Shell({ mode, title, doc, actions, children }: { mode: Mode; title: string; doc?: SigningView; actions?: React.ReactNode; children: React.ReactNode }) {
  useEffect(() => {
    const prev = document.title
    document.title = doc ? `${doc.document.title} · ${title}` : title
    return () => { document.title = prev }
  }, [doc, title])
  return (
    <div className={`sg sg-${mode}`}>
      <header className="sg-top">
        {mode === 'inbox' ? <Link to="/" className="sg-brand" aria-label="Back to Pocket Sign"><img src="/favicon.svg" alt="" /><span>{title}</span></Link>
          : <span className="sg-brand"><img src="/favicon.svg" alt="" /><span>{title}</span></span>}
        {doc && !doc.locked && <span className="sg-doc"><b className="ellipsis">{doc.document.title}</b><span className="muted small ellipsis">from {doc.document.sender.name || doc.document.sender.email}</span></span>}
        <span className="spacer" />
        {actions}
        {mode === 'inbox' && <AskButton />}
      </header>
      <main className="sg-main">{children}</main>
    </div>
  )
}

// ---------- the code screen ----------

function Unlock({ view, call, onTicket }: { view: SigningView; call: <T>(m: string, p: string, b?: unknown) => Promise<T>; onTicket: (t: string) => void }) {
  const [code, setCode] = useState('')
  const [sent, setSent] = useState(false)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const sender = view.document.sender.name || view.document.sender.email || 'The sender'
  const emailOnly = view.needs_email_code && !view.needs_code
  const send = async () => {
    setBusy(true); setErr('')
    try { await call('POST', '/email-code', {}); setSent(true) } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }
  const unlock = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!code.trim()) return
    setBusy(true); setErr('')
    try {
      const r = await call<{ ticket: string }>('POST', '/unlock', { code: code.trim() })
      onTicket(r.ticket)
    } catch (e2) { setErr((e2 as Error).message) } finally { setBusy(false) }
  }
  return (
    <div className="sg-card sg-lock">
      <span className="sg-lock-ico"><Glyph name="lock" size={22} /></span>
      <h2>{view.document.title || 'A document for you'}</h2>
      <p className="muted">{sender} protected this document.</p>
      {view.needs_code && <p>Type the code {sender} gave you{view.needs_email_code ? ', or ask for one by email' : ''}.</p>}
      {emailOnly && !sent && <p>To open it, we email a code to <b>{view.email_hint}</b>.</p>}
      {view.needs_email_code && (sent
        ? <p className="ok-text small">A code is on its way to {view.email_hint}. It works for 15 minutes.</p>
        : <button type="button" className="btn" disabled={busy} onClick={send}><Glyph name="mail" size={15} /> Email me a code</button>)}
      {(view.needs_code || sent) && (
        <form className="sg-code" onSubmit={unlock}>
          <input value={code} onChange={e => setCode(e.target.value)} placeholder="Code" aria-label="Code" autoFocus inputMode={emailOnly ? 'numeric' : undefined} autoComplete="one-time-code" maxLength={40} />
          <button type="submit" className="btn primary" disabled={busy || !code.trim()}>Open</button>
        </form>
      )}
      {err && <p className="danger-text small" role="alert">{err}</p>}
    </div>
  )
}

// ---------- decline / explain ----------

function DeclineDialog({ busy, sender, onClose, onDecline }: { busy: boolean; sender: string; onClose: () => void; onDecline: (reason: string) => void }) {
  const [reason, setReason] = useState('')
  return (
    <Modal title="Decline to sign?" size="sm" onClose={onClose} footer={<>
      <button type="button" className="btn" onClick={onClose}>Go back</button>
      <button type="button" className="btn danger" disabled={busy} onClick={() => onDecline(reason.trim())}>Decline</button>
    </>}>
      <p>{sender} is told you declined, and the document stops here for everyone.</p>
      <label className="ed-field">
        <span className="ed-field-label">Why? <span className="muted small">(optional, they see it)</span></span>
        <textarea rows={3} value={reason} onChange={e => setReason(e.target.value)} maxLength={1000} placeholder="The amount in point 4 is not what we agreed." />
      </label>
    </Modal>
  )
}

function ExplainDialog({ s, onClose }: { s: Summary; onClose: () => void }) {
  const part = (title: string, items: string[]) => items?.length ? <div className="sum-part"><h4>{title}</h4><ul>{items.map((t, i) => <li key={i}>{t}</li>)}</ul></div> : null
  return (
    <Modal title="What you agree to" onClose={onClose} footer={<button type="button" className="btn primary" onClick={onClose}>Close</button>}>
      {s.overview && <p className="sum-overview">{s.overview}</p>}
      {part('Who', s.parties)}
      {part('Money', s.money)}
      {part('Dates', s.dates)}
      {part('What you must do', s.duties)}
      {part('Watch out for', s.watch_out)}
      <p className="muted small">Written by AI from the document's text. It can miss things: the document itself is what you sign.</p>
    </Modal>
  )
}
