// Every document: what waits for me, what waits for others, drafts, signed, and what ended.
import { useEffect, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { api, V1 } from '../lib/api'
import { useApp } from '../lib/app-context'
import { useData, useOnChange } from '../lib/data'
import { DOC_FILTERS } from '../lib/status'
import type { DocumentRow, InboxItem } from '../lib/types'
import { DocRow, InboxRow } from '../components/DocParts'
import { Icon } from '../components/icons'
import { Card, Empty, Loading, PageHeader, errMsg, useDebounce } from '../components/ui'

const PAGE = 50

export default function Documents() {
  const [sp, setSp] = useSearchParams()
  const status = sp.get('status') || 'all'
  const { overview: o } = useData()
  const filters = [{ id: 'to_sign', label: 'To sign' }, ...DOC_FILTERS]
  const count = (id: string) => id === 'to_sign' ? o?.counts.to_sign : id === 'pending' ? o?.counts.pending : id === 'draft' ? o?.counts.draft : undefined
  const pick = (id: string) => {
    const n = new URLSearchParams(sp)
    if (id === 'all') n.delete('status'); else n.set('status', id)
    setSp(n, { replace: true })
  }
  return (
    <div className="stack">
      <PageHeader title={status === 'to_sign' ? 'To sign' : 'Documents'}
        sub={status === 'to_sign' ? 'Documents people on this box sent you to sign.' : 'Everything you sent for signing or signed yourself.'}
        actions={<Link to="/new" className="btn primary hide-xs"><Icon name="plus" size={15} />New document</Link>} />
      <div className="scroll-x no-bar">
        <div className="chips filter-chips" role="tablist" aria-label="Show">
          {filters.map(f => (
            <button key={f.id} type="button" role="tab" aria-selected={status === f.id} className={`chip ${status === f.id ? 'active' : ''}`} onClick={() => pick(f.id)}>
              {f.label}{!!count(f.id) && <span className={`chip-n ${f.id === 'to_sign' ? 'warn' : ''}`}>{count(f.id)}</span>}
            </button>
          ))}
        </div>
      </div>
      {status === 'to_sign' ? <ToSign /> : <DocList status={status} />}
    </div>
  )
}

function DocList({ status }: { status: string }) {
  const [sp, setSp] = useSearchParams()
  const [q, setQ] = useState(sp.get('q') || '')
  const dq = useDebounce(q.trim(), 250)
  const [items, setItems] = useState<DocumentRow[] | null>(null)
  const [total, setTotal] = useState(0)
  const [err, setErr] = useState('')
  const [more, setMore] = useState(false)
  const load = (offset = 0) => {
    const qs = new URLSearchParams({ status, limit: String(PAGE), offset: String(offset) })
    if (dq) qs.set('q', dq)
    return api.get<{ items: DocumentRow[]; total: number }>(`${V1}/documents?${qs}`)
  }
  useEffect(() => {
    let live = true
    load().then(r => { if (live) { setItems(r.items || []); setTotal(r.total); setErr('') } }).catch(e => live && setErr(errMsg(e)))
    const n = new URLSearchParams(sp)
    if (dq) n.set('q', dq); else n.delete('q')
    if (n.toString() !== sp.toString()) setSp(n, { replace: true })
    return () => { live = false }
  }, [status, dq]) // eslint-disable-line react-hooks/exhaustive-deps
  useOnChange(() => { load().then(r => { setItems(r.items || []); setTotal(r.total) }).catch(() => {}) })
  const showMore = async () => {
    if (!items) return
    setMore(true)
    try { const r = await load(items.length); setItems([...items, ...(r.items || [])]); setTotal(r.total) } catch (e) { setErr(errMsg(e)) } finally { setMore(false) }
  }
  return (
    <>
      <div className="row wrap filters">
        <label className="input-ico search-in">
          <Icon name="search" size={15} />
          <input type="search" value={q} onChange={e => setQ(e.target.value)} placeholder="Find by title or person" aria-label="Find a document" />
        </label>
        {items && <span className="muted small">{total === 1 ? '1 document' : `${total} documents`}</span>}
      </div>
      {err && <div className="callout danger"><Icon name="alert" size={15} /><span>{err}</span></div>}
      {!items ? <Loading /> : items.length === 0 ? (
        <Card><Empty icon="file-text" title={dq ? 'Nothing matches' : status === 'draft' ? 'No drafts' : status === 'pending' ? 'Nothing waits for others' : status === 'completed' ? 'Nothing signed yet' : 'No documents yet'}>
          {dq ? 'Try another word.' : <Link to="/new">Send a PDF for signing</Link>}
        </Empty></Card>
      ) : (
        <Card flush>
          <div className="list">{items.map(d => <DocRow key={d.id} d={d} />)}</div>
          {items.length < total && <div className="list-more"><button type="button" className="btn ghost" onClick={showMore} disabled={more}>{more ? 'Loading…' : `Show ${Math.min(PAGE, total - items.length)} more`}</button></div>}
        </Card>
      )}
    </>
  )
}

function ToSign() {
  const { user } = useApp()
  const me = (user?.email || '').toLowerCase()
  const [data, setData] = useState<{ waiting: InboxItem[]; done: InboxItem[] } | null>(null)
  const [err, setErr] = useState('')
  const load = () => api.get<{ waiting: InboxItem[]; done: InboxItem[] }>(`${V1}/inbox`).then(d => { setData({ waiting: d.waiting || [], done: d.done || [] }); setErr('') }).catch(e => setErr(errMsg(e)))
  useEffect(() => { load() }, [])
  useOnChange(load)
  if (err) return <div className="callout danger"><Icon name="alert" size={15} /><span>{err}</span></div>
  if (!data) return <Loading />
  return (
    <>
      {data.waiting.length === 0
        ? <Card><Empty icon="inbox" title="Nothing to sign">When someone on this box sends you a document, it shows here{' '}— and in their email to you.</Empty></Card>
        : <Card title="Waiting for you" flush><div className="list">{data.waiting.map(it => <InboxRow key={it.recipient_id} it={it} />)}</div></Card>}
      {data.done.filter(it => it.sender_email.toLowerCase() !== me).length > 0 && <Card title="You already did your part" sub="Documents others sent you." flush><div className="list">{data.done.filter(it => it.sender_email.toLowerCase() !== me).map(it => <InboxRow key={it.recipient_id} it={it} />)}</div></Card>}
    </>
  )
}
