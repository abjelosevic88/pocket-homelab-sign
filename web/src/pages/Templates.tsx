// Templates: PDFs you send often with the people (roles) and boxes already placed; use one, send it to many, or share a link anyone can sign.
import { useEffect, useRef, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import { api, uploadForm, V1 } from '../lib/api'
import { announceChange, useOnChange } from '../lib/data'
import { ago, fmtBytes, plural } from '../lib/format'
import { roleLabel } from '../lib/status'
import type { Doc, TemplateRow } from '../lib/types'
import { BulkSend, UseTemplate } from '../components/UseTemplate'
import { Icon } from '../components/icons'
import { Card, Confirm, CopyField, Empty, Loading, type MenuItem, MenuButton, Modal, PageHeader, Switch, errMsg, useToast } from '../components/ui'

const MAX = 40 * 1024 * 1024

export default function Templates() {
  const navigate = useNavigate()
  const [sp, setSp] = useSearchParams()
  const { toast } = useToast()
  const [list, setList] = useState<TemplateRow[] | null>(null)
  const [err, setErr] = useState('')
  const [use, setUse] = useState<TemplateRow | null>(null)
  const [bulk, setBulk] = useState<TemplateRow | null>(null)
  const [share, setShare] = useState<TemplateRow | null>(null)
  const [del, setDel] = useState<TemplateRow | null>(null)
  const [busy, setBusy] = useState('')
  const input = useRef<HTMLInputElement>(null)

  const load = () => api.get<TemplateRow[]>(`${V1}/templates`).then(l => { setList(l || []); setErr('') }).catch(e => setErr(errMsg(e)))
  useEffect(() => { load() }, [])
  useOnChange(load)
  // ?use=<id> (from search) opens it
  useEffect(() => {
    const id = Number(sp.get('use'))
    if (id && list) { const t = list.find(x => x.id === id); if (t) setUse(t); setSp(new URLSearchParams(), { replace: true }) }
  }, [list]) // eslint-disable-line react-hooks/exhaustive-deps

  const upload = async (f: File) => {
    if (!/\.pdf$/i.test(f.name) && f.type !== 'application/pdf') { toast('That is not a PDF.', 'err'); return }
    if (f.size > MAX) { toast(`That PDF is ${fmtBytes(f.size)}; the most is ${fmtBytes(MAX)}.`, 'err'); return }
    setBusy('upload')
    try { const d = await uploadForm<Doc>(`${V1}/templates`, f, { title: f.name.replace(/\.pdf$/i, '') }); announceChange(); navigate(`/templates/${d.id}/edit`) } catch (e) { toast(errMsg(e), 'err'); setBusy('') }
  }

  return (
    <div className="stack">
      <PageHeader title="Templates" sub="A PDF you send often — a rental agreement, an NDA, a consent form — with the people and boxes already placed."
        actions={<button type="button" className="btn primary" onClick={() => input.current?.click()} disabled={busy === 'upload'}><Icon name="upload" size={15} />{busy === 'upload' ? 'Uploading…' : 'New template'}</button>} />
      <input ref={input} type="file" accept="application/pdf,.pdf" hidden onChange={e => { const f = e.target.files?.[0]; e.target.value = ''; if (f) upload(f) }} />
      {err && <div className="callout danger"><Icon name="alert" size={15} /><span>{err}</span></div>}
      {!list ? <Loading /> : list.length === 0 ? (
        <Card><Empty icon="template" title="No templates yet">
          Upload a PDF to make one, or open any document and choose “Save as template”.
        </Empty></Card>
      ) : (
        <div className="tpl-grid">
          {list.map(t => {
            const roles = t.roles.filter(r => r.role !== 'cc')
            const items: MenuItem[] = [
              { label: 'Send to several people', icon: 'users', onSelect: () => setBulk(t) },
              { label: t.direct_url ? 'Public link' : 'Make a public link', icon: 'link', onSelect: () => setShare(t) },
              { label: 'Change it', icon: 'edit', onSelect: () => navigate(`/templates/${t.id}/edit`) },
              'sep',
              { label: 'Delete', icon: 'trash', danger: true, onSelect: () => setDel(t) },
            ]
            return (
              <Card key={t.id} className="tpl-card">
                <div className="tpl-head">
                  <span className="list-ico"><Icon name="template" size={16} /></span>
                  <Link to={`/templates/${t.id}/edit`} className="grow row-main">
                    <b className="ellipsis">{t.title || 'Untitled'}</b>
                    <span className="muted small">{plural(t.page_count, 'page')} · used {t.uses ? plural(t.uses, 'time') : 'never'} · changed {ago(t.updated_at)}</span>
                  </Link>
                  <MenuButton label={`More for ${t.title}`} items={items} align="right" className="btn ghost icon-only sm"><Icon name="more" size={16} /></MenuButton>
                </div>
                <div className="tpl-roles">
                  {roles.length === 0 ? <span className="muted small">No people yet — <Link to={`/templates/${t.id}/edit`}>add who signs</Link></span>
                    : roles.map((r, i) => <span key={r.id} className="role-chip"><b>{r.role_name || r.name || `Person ${i + 1}`}</b> {roleLabel(r.role).toLowerCase()}</span>)}
                  {t.direct_url && <span className="role-chip link-chip" title="Anyone with the link can fill it in and sign"><Icon name="link" size={12} />public link</span>}
                </div>
                <div className="row wrap tpl-actions">
                  <button type="button" className="btn primary sm" onClick={() => setUse(t)} disabled={roles.length === 0}><Icon name="send" size={14} />Use</button>
                  <button type="button" className="btn sm" onClick={() => setBulk(t)} disabled={roles.length === 0}><Icon name="users" size={14} />Send to several</button>
                </div>
              </Card>
            )
          })}
        </div>
      )}
      {use && <UseTemplate t={use} onClose={() => setUse(null)} />}
      {bulk && <BulkSend t={bulk} onClose={() => setBulk(null)} />}
      {share && <DirectLink t={share} onClose={() => setShare(null)} onChanged={load} />}
      {del && <Confirm title={`Delete “${del.title}”?`} confirmLabel="Delete" message="Documents already made from it stay as they are. A public link stops working."
        onCancel={() => setDel(null)} onConfirm={async () => { const t = del; setDel(null); try { await api.del(`${V1}/documents/${t.id}`); toast('Deleted'); announceChange() } catch (e) { toast(errMsg(e), 'err') } }} />}
    </div>
  )
}

function DirectLink({ t, onClose, onChanged }: { t: TemplateRow; onClose: () => void; onChanged: () => void }) {
  const { toast } = useToast()
  const [url, setUrl] = useState(t.direct_url)
  const [busy, setBusy] = useState(false)
  const first = t.roles.find(r => r.role !== 'cc')
  const set = async (enabled: boolean) => {
    setBusy(true)
    try { const r = await api.post<{ direct_url: string }>(`${V1}/templates/${t.id}/direct`, { enabled }); setUrl(r.direct_url || ''); onChanged(); toast(enabled ? 'Anyone with the link can sign now' : 'The link is off') } catch (e) { toast(errMsg(e), 'err') } finally { setBusy(false) }
  }
  return (
    <Modal title="A link anyone can sign" onClose={onClose} size="sm" footer={<button type="button" className="btn primary" onClick={onClose}>Done</button>}>
      <div className="stack">
        <p style={{ margin: 0 }}>Put the link on a website or in a message: whoever opens it types their name and email, fills in {first ? <b>{first.role_name || 'the first person'}</b> : 'the first person'}’s boxes and signs. Each time makes a new document you can follow under Documents{t.roles.length > 1 ? ', and the others get their turn after' : ''}.</p>
        <div className="row"><Switch checked={!!url} onChange={set} disabled={busy || !first} label="Public link" /><span>{url ? 'The link works' : 'The link is off'}</span></div>
        {url && <CopyField value={url} label="Public link" />}
        {!first && <p className="bad small">Add at least one person who signs first.</p>}
      </div>
    </Modal>
  )
}
