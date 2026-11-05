// Start a document: upload a PDF, pick one from a Pocket app, or start from a template — to send, or to sign myself.
import { useEffect, useRef, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import { api, uploadForm, V1 } from '../lib/api'
import { useApp } from '../lib/app-context'
import { announceChange } from '../lib/data'
import { fmtBytes } from '../lib/format'
import type { Doc, TemplateRow } from '../lib/types'
import { AppPicker, PICK_APPS, type PickApp, type Picked } from '../components/AppPickers'
import { UseTemplate } from '../components/UseTemplate'
import { Icon } from '../components/icons'
import { Card, CoreHint, PageHeader, Segmented, errMsg, useToast } from '../components/ui'
import { useCrumb } from '../components/Layout'

const MAX = 40 * 1024 * 1024

export default function NewDocument() {
  const [sp, setSp] = useSearchParams()
  const self = sp.get('self') === '1'
  const navigate = useNavigate()
  const { toast } = useToast()
  const { settings } = useApp()
  const [busy, setBusy] = useState('')
  const [drag, setDrag] = useState(false)
  const [picking, setPicking] = useState<PickApp | null>(null)
  const [templates, setTemplates] = useState<TemplateRow[] | null>(null)
  const [useT, setUseT] = useState<TemplateRow | null>(null)
  const input = useRef<HTMLInputElement>(null)
  useCrumb(self ? 'Sign it myself' : '')

  useEffect(() => { api.get<TemplateRow[]>(`${V1}/templates`).then(t => setTemplates(t || [])).catch(() => setTemplates([])) }, [])

  const setSelf = (v: boolean) => { const n = new URLSearchParams(sp); if (v) n.set('self', '1'); else n.delete('self'); setSp(n, { replace: true }) }

  const upload = async (f: File) => {
    if (!/\.pdf$/i.test(f.name) && f.type !== 'application/pdf') { toast('That is not a PDF. Save it as PDF first (Print → Save as PDF).', 'err'); return }
    if (f.size > MAX) { toast(`That PDF is ${fmtBytes(f.size)}; the most is ${fmtBytes(MAX)}.`, 'err'); return }
    setBusy(`Uploading ${f.name}…`)
    try {
      const d = await uploadForm<Doc>(`${V1}/documents`, f, { title: f.name.replace(/\.pdf$/i, ''), self_sign: self ? '1' : '0' })
      announceChange()
      navigate(`/documents/${d.id}/edit`)
    } catch (e) { toast(errMsg(e), 'err'); setBusy('') }
  }

  const imported = async (p: Picked) => {
    setPicking(null)
    setBusy(`Getting “${p.title}”…`)
    try {
      const d = await api.post<Doc>(`${V1}/documents/import`, { app: p.app, id: p.id, path: p.path, title: p.title, self_sign: self })
      announceChange()
      navigate(`/documents/${d.id}/edit`)
    } catch (e) { toast(errMsg(e), 'err'); setBusy('') }
  }

  const coreOn = !!settings?.core_configured && settings?.core_registered !== false
  const anyApp = PICK_APPS.some(a => settings?.[`${a.app}_configured`])
  return (
    <div className="stack loose new-doc">
      <PageHeader title={self ? 'Sign a PDF myself' : 'Send a PDF for signing'}
        sub={self ? 'Fill in and sign it yourself; you get the signed PDF with its certificate.' : 'Upload the PDF, then show where each person signs. They get a link by email.'}
        actions={<Segmented label="What to do" value={self ? 'self' : 'send'} onChange={v => setSelf(v === 'self')}
          options={[{ value: 'send', label: <><Icon name="send" size={14} /> Send to others</> }, { value: 'self', label: <><Icon name="signature" size={14} /> Only me</> }]} />} />

      <div
        className={`dropzone ${drag ? 'over' : ''} ${busy ? 'busy' : ''}`}
        role="button" tabIndex={0} aria-label="Choose a PDF"
        onClick={() => !busy && input.current?.click()}
        onKeyDown={e => { if ((e.key === 'Enter' || e.key === ' ') && !busy) { e.preventDefault(); input.current?.click() } }}
        onDragOver={e => { e.preventDefault(); setDrag(true) }}
        onDragLeave={() => setDrag(false)}
        onDrop={e => { e.preventDefault(); setDrag(false); const f = e.dataTransfer.files?.[0]; if (f && !busy) upload(f) }}>
        <span className="dz-ico"><Icon name={busy ? 'upload' : 'file-plus'} size={28} /></span>
        <b>{busy || 'Drop a PDF here, or choose one'}</b>
        <span className="muted small">{busy ? 'One moment' : `A contract, a quote, a form — up to ${fmtBytes(MAX)}. Word files: save them as PDF first.`}</span>
        {!busy && <span className="btn primary"><Icon name="upload" size={15} />Choose a PDF</span>}
        <input ref={input} type="file" accept="application/pdf,.pdf" hidden onChange={e => { const f = e.target.files?.[0]; e.target.value = ''; if (f) upload(f) }} />
      </div>

      <Card title="From your Pocket apps" sub="Start from a PDF you already keep somewhere else.">
        <div className="app-picks">
          {PICK_APPS.map(a => {
            const on = !!settings?.[`${a.app}_configured`]
            const detail = settings?.[`${a.app}_detail`]
            return (
              <button key={a.app} type="button" className="app-pick" disabled={!on || !!busy} onClick={() => setPicking(a.app)}
                title={on ? a.what : `Not connected${detail ? `: ${detail}` : ''}`}>
                <span className="list-ico"><Icon name={a.icon} size={16} /></span>
                <span className="grow row-main"><b>{a.name}</b><span className="muted small">{on ? a.what : detail ? `Not connected: ${detail}` : 'Not connected'}</span></span>
                {on && <Icon name="chevron-right" size={15} className="muted" />}
              </button>
            )
          })}
        </div>
        {!anyApp && (coreOn
          ? <p className="muted small mt">Switch these on under <Link to="/settings/apps">Settings → Connected apps</Link> (and allow them in Pocket Core → Links).</p>
          : <CoreHint className="mt" />)}
      </Card>

      {!self && (
        <Card title="From a template" sub="A PDF you send often, with the boxes already placed." actions={<Link to="/templates" className="btn ghost sm">Templates</Link>} flush>
          {templates === null ? null : templates.length === 0
            ? <p className="muted pad">No templates yet. Any document can become one (“Save as template”), or <Link to="/templates">upload one</Link>.</p>
            : <div className="list">{templates.slice(0, 8).map(t => (
              <button key={t.id} type="button" className="list-row tpl-pick" onClick={() => setUseT(t)}>
                <span className="list-ico"><Icon name="template" size={16} /></span>
                <span className="grow row-main"><b className="ellipsis">{t.title}</b><span className="muted small ellipsis">{t.roles.map(r => r.role_name || r.name || r.email).filter(Boolean).join(', ') || `${t.page_count} pages`}</span></span>
                <span className="btn sm">Use</span>
              </button>
            ))}</div>}
        </Card>
      )}

      {picking && <AppPicker app={picking} onPick={imported} onClose={() => setPicking(null)} />}
      {useT && <UseTemplate t={useT} onClose={() => setUseT(null)} />}
    </div>
  )
}
