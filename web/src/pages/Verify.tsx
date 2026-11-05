// /check: is this PDF the real signed one? Works without an account (a person who got the PDF by email).
import { useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { upload, V1 } from '../lib/api'
import { useApp } from '../lib/app-context'
import { fmtDateTime } from '../lib/format'
import { docStatusLabel, roleLabel } from '../lib/status'
import type { VerifyResult } from '../lib/types'
import { Icon } from '../components/icons'
import { errMsg } from '../components/ui'

export default function Verify() {
  const { user, status } = useApp()
  const [res, setRes] = useState<(VerifyResult & { file: string }) | null>(null)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [drag, setDrag] = useState(false)
  const input = useRef<HTMLInputElement>(null)
  const title = status?.title || 'Pocket Sign'

  const check = async (f: File) => {
    setBusy(true); setErr(''); setRes(null)
    try {
      const r = await upload<VerifyResult>(user ? `${V1}/verify` : `${V1}/public/verify`, 'file', f)
      setRes({ ...r, file: f.name })
    } catch (e) { setErr(errMsg(e)) } finally { setBusy(false) }
  }

  return (
    <div className="public-page">
      <header className="public-head">
        <img src="/favicon.svg" alt="" width={28} height={28} />
        <span className="public-brand">{title}</span>
        <span className="spacer" />
        {user && <Link to="/" className="btn ghost sm"><Icon name="chevron-left" size={15} />Back</Link>}
      </header>
      <main className="public-main">
        <div className="verify-card">
          <span className="verify-ico"><Icon name="check-shield" size={26} /></span>
          <h1>Check a signed PDF</h1>
          <p className="muted">Is this the real signed document, exactly as it was when everyone signed? Choose the PDF — it is compared by its fingerprint and nothing is kept.</p>

          <div className={`dropzone ${drag ? 'over' : ''} ${busy ? 'busy' : ''}`} role="button" tabIndex={0} aria-label="Choose a PDF to check"
            onClick={() => !busy && input.current?.click()}
            onKeyDown={e => { if ((e.key === 'Enter' || e.key === ' ') && !busy) { e.preventDefault(); input.current?.click() } }}
            onDragOver={e => { e.preventDefault(); setDrag(true) }} onDragLeave={() => setDrag(false)}
            onDrop={e => { e.preventDefault(); setDrag(false); const f = e.dataTransfer.files?.[0]; if (f && !busy) check(f) }}>
            <span className="dz-ico"><Icon name={busy ? 'refresh' : 'file-check'} size={26} className={busy ? 'spin' : ''} /></span>
            <b>{busy ? 'Checking…' : 'Drop the PDF here, or choose it'}</b>
            {!busy && <span className="btn primary"><Icon name="upload" size={15} />Choose a PDF</span>}
            <input ref={input} type="file" accept="application/pdf,.pdf" hidden onChange={e => { const f = e.target.files?.[0]; e.target.value = ''; if (f) check(f) }} />
          </div>

          {err && <div className="callout danger"><Icon name="alert" size={15} /><span>{err}</span></div>}
          {res && <Verdict r={res} />}
        </div>
        <p className="muted small public-foot">Signed with {title}: every signed PDF carries a certificate page with who signed when, and a digital seal your PDF reader can show.</p>
      </main>
    </div>
  )
}

function Verdict({ r }: { r: VerifyResult & { file: string } }) {
  if (r.match && r.kind === 'signed' && r.document) {
    const d = r.document
    return (
      <div className="verdict ok">
        <Icon name="check-circle" size={22} />
        <div>
          <b>This is the real signed document.</b>
          <p>“{d.title}”{d.completed_at ? `, signed by everyone on ${fmtDateTime(d.completed_at)}` : ''}. It has not been changed since.</p>
          {d.signers.length > 0 && <ul className="verdict-list">{d.signers.map((s, i) => <li key={i}><Icon name="signature" size={13} />{s.name} <span className="muted">— {roleLabel(s.role).toLowerCase()}{s.done_at ? `, ${fmtDateTime(s.done_at)}` : ''}</span></li>)}</ul>}
          <SealLine r={r} />
          <code className="hash small">{r.sha256}</code>
        </div>
      </div>
    )
  }
  if (r.match && r.kind === 'original' && r.document) {
    return (
      <div className="verdict warn">
        <Icon name="info" size={22} />
        <div>
          <b>This is the PDF before anyone signed it.</b>
          <p>It is the original of “{r.document.title}” ({docStatusLabel(r.document.status).toLowerCase()}). The signed version is a different file — the one sent when everyone had signed.</p>
          <code className="hash small">{r.sha256}</code>
        </div>
      </div>
    )
  }
  return (
    <div className="verdict bad">
      <Icon name="x-circle" size={22} />
      <div>
        <b>We do not know this file.</b>
        <p>“{r.file}” is not a document signed here, or it was changed after signing (even saving it again in another app changes it). Compare it with the signed PDF you got by email.</p>
        <SealLine r={r} />
        <code className="hash small">{r.sha256}</code>
      </div>
    </div>
  )
}

/** What the PDF's own digital seal says, read from the file itself. */
function SealLine({ r }: { r: VerifyResult }) {
  const seal = r.seal
  if (!seal) return null
  if (!seal.signed) return <p className="seal-line muted small"><Icon name="seal" size={13} />It has no digital seal.</p>
  if (seal.valid) return <p className="seal-line small"><Icon name="seal" size={13} />Its digital seal{seal.name ? ` from ${seal.name}` : ''} is intact{seal.at ? ` (sealed ${fmtDateTime(seal.at)})` : ''}: nothing in it changed since.</p>
  return <p className="seal-line bad small"><Icon name="alert" size={13} />It has a digital seal{seal.name ? ` from ${seal.name}` : ''}, but the file was changed after it was sealed{seal.error ? ` (${seal.error})` : ''}.</p>
}
