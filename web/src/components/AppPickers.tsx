// Pick a PDF in another Pocket app (Documents, Files, Invoicing) to start a document from.
import { useEffect, useState } from 'react'
import { api, V1 } from '../lib/api'
import { fmtBytes, fmtDate } from '../lib/format'
import type { PickResult, PickedDocument, PickedFile, PickedInvoice } from '../lib/types'
import { Icon } from './icons'
import { Loading, Modal, errMsg, useDebounce } from './ui'

export type PickApp = 'documents' | 'files' | 'invoicing'
export type Picked = { app: PickApp; id?: number; path?: string; title: string }

export const PICK_APPS: { app: PickApp; name: string; icon: string; what: string }[] = [
  { app: 'documents', name: 'Pocket Documents', icon: 'archive', what: 'A PDF from your archive' },
  { app: 'files', name: 'Pocket Files', icon: 'folder', what: 'A PDF from your files' },
  { app: 'invoicing', name: 'Pocket Invoicing', icon: 'receipt', what: 'An invoice to get signed' },
]

export function AppPicker({ app, onPick, onClose }: { app: PickApp; onPick: (p: Picked) => void; onClose: () => void }) {
  const meta = PICK_APPS.find(a => a.app === app)!
  return (
    <Modal title={`Pick from ${meta.name}`} onClose={onClose} size="lg" className="picker-modal">
      {app === 'files' ? <FilesPick onPick={onPick} /> : <SearchPick app={app} onPick={onPick} />}
    </Modal>
  )
}

function Problem({ r }: { r: PickResult<unknown> }) {
  return (
    <div className="callout warn"><Icon name="alert" size={15} />
      <div>{r.error || 'Not connected.'}{' '}<span className="muted">Settings → Connected apps.</span>{r.app_url && <> <a href={r.app_url} target="_blank" rel="noreferrer">Open the app</a></>}</div>
    </div>
  )
}

function SearchPick({ app, onPick }: { app: 'documents' | 'invoicing'; onPick: (p: Picked) => void }) {
  const [q, setQ] = useState('')
  const dq = useDebounce(q.trim(), 250)
  const [res, setRes] = useState<PickResult<PickedDocument | PickedInvoice> | null>(null)
  const [err, setErr] = useState('')
  useEffect(() => {
    let live = true
    setErr('')
    api.get<PickResult<PickedDocument | PickedInvoice>>(`${V1}/links/${app}?q=${encodeURIComponent(dq)}`)
      .then(r => { if (live) setRes(r) }).catch(e => live && setErr(errMsg(e)))
    return () => { live = false }
  }, [app, dq])
  return (
    <div className="stack">
      <label className="input-ico pick-search"><Icon name="search" size={15} />
        <input autoFocus value={q} onChange={e => setQ(e.target.value)} placeholder={app === 'invoicing' ? 'Invoice number or client' : 'Title, correspondent or words in it'} />
      </label>
      {err && <div className="callout danger"><Icon name="alert" size={15} /><span>{err}</span></div>}
      {!res && !err ? <Loading /> : res && !res.connected ? <Problem r={res} /> : (
        <div className="pick-list">
          {res && res.items.length === 0 && <p className="muted pick-empty">Nothing found.</p>}
          {app === 'documents' && (res?.items as PickedDocument[] || []).map(d => (
            <button key={d.id} type="button" className="pick-row" onClick={() => onPick({ app, id: d.id, title: d.title })}>
              <span className="list-ico sm"><Icon name="file-text" size={14} /></span>
              <span className="grow row-main"><b className="ellipsis">{d.title}</b><span className="muted small">{[d.correspondent, d.created && fmtDate(d.created)].filter(Boolean).join(' · ')}</span></span>
            </button>
          ))}
          {app === 'invoicing' && (res?.items as PickedInvoice[] || []).map(i => (
            <button key={i.id} type="button" className="pick-row" onClick={() => onPick({ app, id: i.id, title: `Invoice ${i.number}${i.client ? ` — ${i.client}` : ''}` })}>
              <span className="list-ico sm"><Icon name="receipt" size={14} /></span>
              <span className="grow row-main"><b className="ellipsis">{i.number} {i.client && <span className="muted">· {i.client}</span>}</b>
                <span className="muted small">{[i.issued_on && fmtDate(i.issued_on), i.total != null && `${(i.total / 100).toLocaleString(undefined, { minimumFractionDigits: 2 })} ${i.currency}`, i.status].filter(Boolean).join(' · ')}</span></span>
            </button>
          ))}
        </div>
      )}
    </div>
  )
}

function FilesPick({ onPick }: { onPick: (p: Picked) => void }) {
  const [path, setPath] = useState('')
  const [res, setRes] = useState<PickResult<PickedFile> | null>(null)
  const [err, setErr] = useState('')
  useEffect(() => {
    let live = true
    setRes(null); setErr('')
    api.get<PickResult<PickedFile>>(`${V1}/links/files?path=${encodeURIComponent(path)}`)
      .then(r => { if (live) setRes(r) }).catch(e => live && setErr(errMsg(e)))
    return () => { live = false }
  }, [path])
  const parts = path.split('/').filter(Boolean)
  return (
    <div className="stack">
      <nav className="crumbs" aria-label="Folder">
        <button type="button" className="link-btn" onClick={() => setPath('')}><Icon name="home" size={14} /> My files</button>
        {parts.map((p, i) => <span key={i} className="row"><Icon name="chevron-right" size={13} className="muted" /><button type="button" className="link-btn" onClick={() => setPath(parts.slice(0, i + 1).join('/'))}>{p}</button></span>)}
      </nav>
      {err && <div className="callout danger"><Icon name="alert" size={15} /><span>{err}</span></div>}
      {!res && !err ? <Loading /> : res && !res.connected ? <Problem r={res} /> : (
        <div className="pick-list">
          {res && res.items.length === 0 && <p className="muted pick-empty">No folders or PDFs here.</p>}
          {(res?.items || []).map(f => (
            <button key={f.path} type="button" className="pick-row" onClick={() => f.dir ? setPath(f.path.replace(/^\/+/, '')) : onPick({ app: 'files', path: f.path, title: f.name.replace(/\.pdf$/i, '') })}>
              <span className="list-ico sm"><Icon name={f.dir ? 'folder' : 'file-text'} size={14} /></span>
              <span className="grow row-main"><b className="ellipsis">{f.name}</b>{!f.dir && <span className="muted small">{[fmtBytes(f.size), f.modified && fmtDate(f.modified)].filter(Boolean).join(' · ')}</span>}</span>
              {f.dir && <Icon name="chevron-right" size={14} className="muted" />}
            </button>
          ))}
        </div>
      )}
    </div>
  )
}
