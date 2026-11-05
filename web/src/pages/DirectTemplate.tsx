// A template's public link: anyone with it fills in their name and email
// and gets their own copy to sign.
import { useEffect, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { ApiError, V1 } from '../lib/api'
import type { FieldKind, PageSize } from '../lib/types'
import { FIELD_LABELS } from '../lib/fields'
import { Loading } from '../components/ui'
import { Glyph } from '../components/pdf/glyphs'
import '../styles/editor.css'

interface DirectView { title: string; sender: { name: string }; role_name: string; pages: PageSize[]; fields: { kind: FieldKind }[] }

const EMAIL = /^[^\s@]+@[^\s@]+\.[^\s@]+$/

export default function DirectTemplate() {
  const { token = '' } = useParams()
  const nav = useNavigate()
  const url = `${V1}/public/template/${encodeURIComponent(token)}`
  const [view, setView] = useState<DirectView | null>(null)
  const [error, setError] = useState('')
  const [name, setName] = useState('')
  const [email, setEmail] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')

  useEffect(() => {
    fetch(url, { credentials: 'same-origin' }).then(async r => {
      const j = await r.json().catch(() => ({}))
      if (!r.ok) throw new ApiError(r.status, j.error || r.statusText, j)
      setView(j as DirectView)
      document.title = `${(j as DirectView).title} · Pocket Sign`
    }).catch(e => setError((e as ApiError).status === 404 ? 'This link does not work any more. Ask the person who shared it for a new one.' : (e as Error).message))
  }, [url])

  const start = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!name.trim()) { setErr('Type your name.'); return }
    if (!EMAIL.test(email.trim())) { setErr('Type your email address, so you get the signed copy.'); return }
    setBusy(true); setErr('')
    try {
      const r = await fetch(url, { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name: name.trim(), email: email.trim().toLowerCase() }) })
      const j = await r.json().catch(() => ({}))
      if (!r.ok) throw new Error(j.error || r.statusText)
      nav(`/s/${encodeURIComponent((j as { token: string }).token)}`, { replace: true })
    } catch (e2) { setErr((e2 as Error).message) } finally { setBusy(false) }
  }

  const kinds = view ? [...new Set(view.fields.map(f => f.kind))].filter(k => k !== 'date').map(k => FIELD_LABELS[k]?.toLowerCase()).filter(Boolean) : []
  return (
    <div className="sg sg-public">
      <header className="sg-top"><span className="sg-brand"><img src="/favicon.svg" alt="" /><span>Pocket Sign</span></span></header>
      <main className="sg-main">
        <div className="sg-col">
          {error ? <div className="sg-card sg-center"><Glyph name="alert" size={22} /><h2>This link does not work</h2><p className="muted">{error}</p></div>
            : !view ? <div className="sg-center"><Loading /></div>
            : (
              <form className="sg-card sg-direct" onSubmit={start}>
                <span className="sg-lock-ico"><Glyph name="pen" size={22} /></span>
                <h2>{view.title}</h2>
                <p className="muted">{view.sender.name ? <><b>{view.sender.name}</b> asks you to fill in and sign this</> : 'Fill in and sign this'}{view.role_name ? <> as <b>{view.role_name.toLowerCase()}</b></> : null}. {view.pages.length} {view.pages.length === 1 ? 'page' : 'pages'}{kinds.length ? `; you add your ${joinWords(kinds)}` : ''}.</p>
                <p>Fill in your name and email to start. You get your own copy, and the signed PDF by email at the end.</p>
                <label className="ed-field"><span className="ed-field-label">Your name</span><input value={name} onChange={e => setName(e.target.value)} autoComplete="name" autoFocus maxLength={120} /></label>
                <label className="ed-field"><span className="ed-field-label">Your email</span><input type="email" inputMode="email" value={email} onChange={e => setEmail(e.target.value)} autoComplete="email" maxLength={200} /></label>
                {err && <p className="danger-text small" role="alert">{err}</p>}
                <button type="submit" className="btn primary lg" disabled={busy}>{busy ? 'Starting…' : 'Start'}</button>
              </form>
            )}
        </div>
      </main>
    </div>
  )
}

function joinWords(w: string[]): string {
  if (w.length <= 1) return w.join('')
  return w.slice(0, -1).join(', ') + ' and ' + w[w.length - 1]
}
