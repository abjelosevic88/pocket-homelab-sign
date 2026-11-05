// Prepare a document (or a template): who it goes to, and where each of them
// signs or fills something in. Saves by itself as you go.
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import type { PDFDocumentProxy } from 'pdfjs-dist'
import { api, ApiError, V1 } from '../lib/api'
import { useApp } from '../lib/app-context'
import type { DetectedField, Doc, Field, FieldInput, FieldKind, OrderMode, Recipient, RecipientInput, Role, SendResult } from '../lib/types'
import { FIELD_KINDS, defaultSize, detectFields, fitInPage, kindInfo, recipientColor, type TextRun } from '../lib/fields'
import { fullText, textRuns } from '../lib/pdf'
import { ROLE_OPTIONS, roleLabel } from '../lib/status'
import { Loading, Modal, Segmented, Switch, copyText, modalOpen, useIsMobile, useMediaQuery, useToast } from '../components/ui'
import { Select } from '../components/Select'
import { AskButton } from '../components/AskButton'
import PeoplePicker from '../components/PeoplePicker'
import PdfPages, { scrollToSpot, type PageGeom } from '../components/pdf/PdfPages'
import PdfThumb from '../components/pdf/PdfThumb'
import EditorBox, { type BoxDraft, type PersonChip } from '../components/pdf/EditorBox'
import { Glyph } from '../components/pdf/glyphs'
import '../styles/editor.css'

interface PersonDraft {
  key: string
  name: string
  email: string
  role: Role
  role_name: string
  /** undefined = keep what is saved, '' = remove, else a new code */
  access_code?: string
  has_access_code: boolean
  verify_email: boolean
  contact_id: number | null
}

type SaveState = 'saved' | 'dirty' | 'saving' | 'error' | 'email'
const EMAIL = /^[^\s@]+@[^\s@]+\.[^\s@]+$/
let seq = 0
const newKey = (p: string) => `${p}${Date.now().toString(36)}${(seq++).toString(36)}`

export default function Editor({ kind }: { kind: 'document' | 'template' }) {
  const { id } = useParams()
  const docId = Number(id)
  const nav = useNavigate()
  const { toast } = useToast()
  const { user } = useApp()
  const mobile = useIsMobile()
  const wide = useMediaQuery('(min-width: 1100px)')

  const [doc, setDoc] = useState<Doc | null>(null)
  const [loadErr, setLoadErr] = useState('')
  const [title, setTitle] = useState('')
  const [orderMode, setOrderMode] = useState<OrderMode>('parallel')
  const [people, setPeople] = useState<PersonDraft[]>([])
  const [boxes, setBoxes] = useState<BoxDraft[]>([])
  const [active, setActive] = useState('') // person whose boxes get placed
  const [selected, setSelected] = useState<string | null>(null)
  const [placing, setPlacing] = useState<FieldKind | null>(null)
  const [saveState, setSaveState] = useState<SaveState>('saved')
  const [sheet, setSheet] = useState<'' | 'people' | 'boxes'>('')
  const [sendOpen, setSendOpen] = useState(false)
  const [visiblePage, setVisiblePage] = useState(1)
  const [ai, setAi] = useState<{ ready: boolean; detail: string }>({ ready: false, detail: '' })
  const [finding, setFinding] = useState<'' | 'find' | 'ai'>('')
  const main = useRef<HTMLDivElement>(null)
  const pdfRef = useRef<PDFDocumentProxy | null>(null)
  const runsRef = useRef<TextRun[] | null>(null)

  const isTemplate = kind === 'template' || doc?.kind === 'template'
  const selfSign = !!doc?.self_sign
  const editable = doc?.status === 'draft'
  const pdfUrl = `${V1}/documents/${docId}/pdf`

  // ---------- autosave ----------
  const ids = useRef(new Map<string, number>()) // draft key → saved id (people and boxes)
  const dirty = useRef({ meta: false, people: false, boxes: false })
  const latest = useRef({ title, orderMode, people, boxes })
  latest.current = { title, orderMode, people, boxes }
  const timer = useRef<number | undefined>(undefined)
  const running = useRef<Promise<boolean> | null>(null)

  const anyDirty = () => dirty.current.meta || dirty.current.people || dirty.current.boxes
  const isTemplateRef = useRef(kind === 'template')
  const waitingEmail = () => !isTemplateRef.current && latest.current.people.some(p => !EMAIL.test(p.email.trim()))

  const saveOnce = async (): Promise<boolean> => {
    const { title, orderMode, people, boxes } = latest.current
    // a person is saved once their email is complete (a template's people need none)
    const waitEmail = !isTemplateRef.current && (dirty.current.people || dirty.current.boxes) && people.some(p => !EMAIL.test(p.email.trim()))
    const d = { ...dirty.current }
    if (waitEmail) { d.people = false; d.boxes = false }
    dirty.current = { meta: false, people: dirty.current.people && waitEmail, boxes: dirty.current.boxes && waitEmail }
    if (!d.meta && !d.people && !d.boxes) { setSaveState(waitEmail ? 'email' : 'saved'); return true }
    setSaveState('saving')
    try {
      if (d.meta) await api.put(`${V1}/documents/${docId}`, { title: title.trim() || 'Untitled', order_mode: orderMode })
      if (d.people) {
        const input: RecipientInput[] = people.map((p, i) => {
          const r: RecipientInput = { id: ids.current.get(p.key), name: p.name.trim(), email: p.email.trim().toLowerCase(), role: p.role, role_name: p.role_name.trim(), position: i + 1, verify_email: p.verify_email, contact_id: p.contact_id }
          if (p.access_code !== undefined) r.access_code = p.access_code
          return r
        })
        const saved = await api.put<Recipient[]>(`${V1}/documents/${docId}/recipients`, input)
        matchPeople(people, input, saved, ids.current)
        const sentCodes = new Map(people.filter(p => p.access_code !== undefined).map(p => [p.key, p.access_code!]))
        if (sentCodes.size) setPeople(ps => ps.map(p => sentCodes.has(p.key) && p.access_code === sentCodes.get(p.key) ? { ...p, access_code: undefined, has_access_code: sentCodes.get(p.key) !== '' } : p))
      }
      if (d.boxes || d.people) {
        const missing = boxes.filter(b => !ids.current.has(b.personKey))
        if (missing.length) throw new Error('some boxes belong to someone who is not saved yet')
        const input: FieldInput[] = boxes.map(b => ({ id: ids.current.get(b.key), recipient_id: ids.current.get(b.personKey)!, kind: b.kind, page: b.page, x: round(b.x), y: round(b.y), w: round(b.w), h: round(b.h), required: b.required, label: b.label }))
        const saved = await api.put<Field[]>(`${V1}/documents/${docId}/fields`, input)
        matchBoxes(boxes, input, saved, ids.current)
      }
      setSaveState(waitEmail ? 'email' : anyDirty() ? 'dirty' : 'saved')
      return true
    } catch (e) {
      // put the work back so the next change (or Retry) saves it again
      dirty.current = { meta: dirty.current.meta || d.meta, people: dirty.current.people || d.people, boxes: dirty.current.boxes || d.boxes }
      setSaveState('error')
      toast(`Not saved: ${errText(e)}`, 'err')
      return false
    }
  }

  const flush = async (): Promise<boolean> => {
    window.clearTimeout(timer.current)
    if (running.current) await running.current
    if (!anyDirty()) return true
    const p = saveOnce()
    running.current = p
    const ok = await p
    running.current = null
    if (ok && anyDirty() && !waitingEmail()) return flush()
    return ok
  }
  const schedule = (ms = 700) => {
    window.clearTimeout(timer.current)
    timer.current = window.setTimeout(() => { void flush() }, ms)
  }
  const mark = (what: 'meta' | 'people' | 'boxes') => {
    dirty.current[what] = true
    setSaveState('dirty')
    schedule()
  }
  // save before leaving
  useEffect(() => {
    const h = (e: BeforeUnloadEvent) => { if (anyDirty() || running.current) { e.preventDefault(); void flush() } }
    window.addEventListener('beforeunload', h)
    return () => { window.removeEventListener('beforeunload', h); window.clearTimeout(timer.current); if (anyDirty()) void saveOnce() }
  }, []) // eslint-disable-line react-hooks/exhaustive-deps

  // ---------- loading ----------
  useEffect(() => {
    let live = true
    api.get<Doc>(`${V1}/documents/${docId}`).then(d => {
      if (!live) return
      setDoc(d)
      isTemplateRef.current = kind === 'template' || d.kind === 'template'
      setTitle(d.title)
      setOrderMode(d.order_mode)
      const ps: PersonDraft[] = [...d.recipients].sort((a, b) => a.position - b.position).map(r => {
        const key = `p${r.id}`
        ids.current.set(key, r.id)
        return { key, name: r.name, email: r.email, role: r.role, role_name: r.role_name, has_access_code: r.has_access_code, verify_email: r.verify_email, contact_id: r.contact_id }
      })
      const bs: BoxDraft[] = d.fields.map(f => {
        const key = `f${f.id}`
        ids.current.set(key, f.id)
        return { key, personKey: `p${f.recipient_id}`, kind: f.kind, page: f.page, x: f.x, y: f.y, w: f.w, h: f.h, required: f.required, label: f.label }
      })
      if (d.self_sign && ps.length === 0 && user && d.status === 'draft') {
        ps.push({ key: newKey('n'), name: user.name || user.email, email: user.email, role: 'signer', role_name: '', has_access_code: false, verify_email: false, contact_id: null })
        latest.current = { ...latest.current, people: ps }
        dirty.current.people = true
        schedule(0)
      }
      setBoxes(bs)
      setPeople(ps)
      setActive(ps.find(p => p.role === 'signer')?.key || ps[0]?.key || '')
    }).catch(e => { if (live) setLoadErr(errText(e)) })
    api.get<{ ready: boolean; detail: string }>(`${V1}/ai/status`).then(s => { if (live) setAi(s) }).catch(() => {})
    return () => { live = false }
  }, [docId]) // eslint-disable-line react-hooks/exhaustive-deps

  // the PDF's words, once, for search and AI
  const onPdf = useCallback((pdf: PDFDocumentProxy) => {
    pdfRef.current = pdf
    if (doc && !doc.has_text && doc.status === 'draft') {
      fullText(pdf).then(text => { if (text.trim()) return api.put(`${V1}/documents/${docId}`, { text }) }).catch(() => {})
    }
  }, [doc, docId])

  // ---------- people ----------
  const colorOf = useCallback((key: string) => recipientColor(Math.max(0, people.findIndex(p => p.key === key))), [people])
  const chips: PersonChip[] = useMemo(() => people.filter(p => p.role === 'signer' || isTemplate).map(p => ({ key: p.key, name: personName(p, isTemplate), color: colorOf(p.key) })), [people, isTemplate, colorOf])

  const updatePerson = (key: string, patch: Partial<PersonDraft>) => {
    setPeople(ps => ps.map(p => p.key === key ? { ...p, ...patch } : p))
    mark('people')
  }
  const addPerson = (p?: Partial<PersonDraft>) => {
    const np: PersonDraft = { key: newKey('n'), name: '', email: '', role: 'signer', role_name: '', has_access_code: false, verify_email: false, contact_id: null, ...p }
    setPeople(ps => [...ps, np])
    setActive(np.key)
    mark('people')
    return np.key
  }
  const removePerson = (key: string) => {
    setPeople(ps => ps.filter(p => p.key !== key))
    setBoxes(bs => bs.filter(b => b.personKey !== key))
    if (active === key) setActive(people.find(p => p.key !== key)?.key || '')
    mark('people')
  }
  const movePerson = (key: string, dir: -1 | 1) => {
    setPeople(ps => {
      const i = ps.findIndex(p => p.key === key), j = i + dir
      if (i < 0 || j < 0 || j >= ps.length) return ps
      const out = ps.slice()
      ;[out[i], out[j]] = [out[j]!, out[i]!]
      return out
    })
    mark('people')
  }
  const meInList = !!user && people.some(p => p.email.toLowerCase() === user.email.toLowerCase())

  // ---------- boxes ----------
  const pageSize = (page: number) => doc?.file.pages[page - 1]
  const placeAt = (kindToPlace: FieldKind, page: number, fx: number, fy: number) => {
    // boxes go to the chosen person when they sign, else to the first person who signs
    const chosen = people.find(p => p.key === active)
    let owner = chosen && (chosen.role === 'signer' || isTemplate) ? chosen.key : people.find(p => p.role === 'signer')?.key || chosen?.key || ''
    if (!owner) owner = addPerson(selfSign && user ? { name: user.name || user.email, email: user.email } : {})
    if (owner !== active) setActive(owner)
    const size = defaultSize(kindToPlace, pageSize(page))
    const b: BoxDraft = fitInPage({ key: newKey('b'), personKey: owner, kind: kindToPlace, page, x: fx - size.w / 2, y: fy - size.h / 2, w: size.w, h: size.h, required: kindToPlace !== 'checkbox', label: '' })
    setBoxes(bs => [...bs, b])
    setSelected(b.key)
    // boxes are for people who sign
    if (!isTemplate && people.some(p => p.key === owner && p.role !== 'signer')) {
      setPeople(ps => ps.map(p => p.key === owner ? { ...p, role: 'signer' } : p))
      mark('people')
    }
    mark('boxes')
  }
  const changeBox = (key: string, patch: Partial<BoxDraft>, done: boolean) => {
    if (Object.keys(patch).length) setBoxes(bs => bs.map(b => b.key === key ? { ...b, ...patch } : b))
    if (done) mark('boxes')
  }
  const deleteBox = (key: string) => { setBoxes(bs => bs.filter(b => b.key !== key)); setSelected(null); mark('boxes') }
  const duplicateBox = (key: string) => {
    const b = boxes.find(x => x.key === key)
    if (!b) return
    const nb = fitInPage({ ...b, key: newKey('b'), y: b.y + b.h + 0.01 })
    setBoxes(bs => [...bs, nb])
    setSelected(nb.key)
    mark('boxes')
  }

  // keyboard: nudge, delete, copy, cancel
  useEffect(() => {
    const h = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement
      if (t?.closest('input, textarea, [contenteditable="true"], .sel') || modalOpen()) return
      if (e.key === 'Escape') { if (placing) setPlacing(null); else setSelected(null); return }
      if (!selected || !editable) return
      const b = boxes.find(x => x.key === selected)
      if (!b) return
      const step = e.shiftKey ? 0.01 : 0.002
      const nudge = (dx: number, dy: number) => { e.preventDefault(); changeBox(b.key, fitInPage({ ...b, x: b.x + dx, y: b.y + dy }), true) }
      if (e.key === 'ArrowLeft') nudge(-step, 0)
      else if (e.key === 'ArrowRight') nudge(step, 0)
      else if (e.key === 'ArrowUp') nudge(0, -step)
      else if (e.key === 'ArrowDown') nudge(0, step)
      else if (e.key === 'Delete' || e.key === 'Backspace') { e.preventDefault(); deleteBox(b.key) }
      else if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'd') { e.preventDefault(); duplicateBox(b.key) }
    }
    window.addEventListener('keydown', h)
    return () => window.removeEventListener('keydown', h)
  }) // eslint-disable-line react-hooks/exhaustive-deps

  // ---------- find where to sign ----------
  const getRuns = async (): Promise<TextRun[]> => {
    if (runsRef.current) return runsRef.current
    if (!pdfRef.current) throw new Error('the PDF is still opening')
    runsRef.current = await textRuns(pdfRef.current)
    return runsRef.current
  }
  const signers = () => people.filter(p => p.role === 'signer' || isTemplate)
  const addSuggestions = (list: { kind: FieldKind; page: number; x: number; y: number; w: number; h: number; label: string; recipient_index: number }[]) => {
    let keys = signers().map(p => p.key)
    if (!keys.length) keys = [addPerson(selfSign && user ? { name: user.name || user.email, email: user.email } : {})]
    const fresh = list.filter(s => !boxes.some(b => b.page === s.page && Math.abs(b.x - s.x) < 0.03 && Math.abs(b.y - s.y) < 0.02))
    const nb: BoxDraft[] = fresh.map(s => fitInPage({ key: newKey('b'), personKey: keys[Math.min(keys.length - 1, Math.max(0, s.recipient_index || 0))]!, kind: s.kind, page: s.page, x: s.x, y: s.y, w: s.w, h: s.h, required: s.kind !== 'checkbox', label: s.label || '' }))
    if (!nb.length) return 0
    setBoxes(bs => [...bs, ...nb])
    mark('boxes')
    scrollToSpot(main.current, nb[0]!.page, nb[0]!.y)
    return nb.length
  }
  const findBoxes = async () => {
    setFinding('find')
    try {
      const runs = await getRuns()
      const found = detectFields(runs, doc?.file.pages || [], Math.max(1, signers().length))
      const n = addSuggestions(found)
      if (n) toast(`Added ${n} ${n === 1 ? 'box' : 'boxes'} where the document asks for them. Check them before sending.`)
      else if (found.length) toast('The places to sign already have boxes.')
      else toast(runs.length ? 'No signature lines found. Place the boxes yourself' + (ai.ready ? ', or ask AI.' : '.') : 'This PDF has no readable words (a scan?). Place the boxes yourself.', 'err')
    } catch (e) { toast(errText(e), 'err') } finally { setFinding('') }
  }
  const askAI = async () => {
    setFinding('ai')
    try {
      const runs = await getRuns()
      if (!runs.length) { toast('This PDF has no readable words (a scan?), so AI cannot read it.', 'err'); return }
      const items = runs.slice(0, 2500).map(r => ({ page: r.page, text: r.text.slice(0, 200), x: round(r.x), y: round(r.y), w: round(r.w), h: round(r.h) }))
      const res = await api.post<{ fields: DetectedField[] }>(`${V1}/ai/fields`, { document_id: docId, items })
      const n = addSuggestions(res.fields || [])
      toast(n ? `AI placed ${n} ${n === 1 ? 'box' : 'boxes'}. Check them before sending.` : 'AI found no new places to sign.', n ? 'ok' : 'err')
    } catch (e) { toast(`AI: ${errText(e)}`, 'err') } finally { setFinding('') }
  }

  // ---------- leaving / sending ----------
  const back = isTemplate ? '/templates' : `/documents/${docId}`
  const issues = useMemo(() => checkReady(people, boxes, isTemplate, selfSign), [people, boxes, isTemplate, selfSign])
  const primary = async () => {
    if (waitingEmail()) { toast(issues[0] || 'Every person needs an email address.', 'err'); return }
    if (!(await flush())) return
    if (isTemplate) {
      if (issues.length) { toast(issues[0]!, 'err'); return }
      toast('Template saved')
      nav('/templates')
      return
    }
    if (selfSign) {
      if (issues.length) { toast(issues[0]!, 'err'); return }
      try {
        const res = await api.post<SendResult>(`${V1}/documents/${docId}/send`, {})
        const me = res.document.recipients.find(r => user && r.email.toLowerCase() === user.email.toLowerCase()) || res.document.recipients[0]
        nav(me ? `/inbox/${me.id}` : `/documents/${docId}`)
      } catch (e) { toast(errText(e), 'err') }
      return
    }
    setSendOpen(true)
  }

  if (loadErr) return <div className="ed-msg"><p>{loadErr}</p><Link to="/" className="btn">Back</Link></div>
  if (!doc) return <div className="ed-msg"><Loading /></div>

  const activePerson = people.find(p => p.key === active)
  const placingFor = activePerson ? personName(activePerson, isTemplate) : 'the first signer'

  const overlay = (g: PageGeom) => (
    <>
      {boxes.filter(b => b.page === g.page).map(b => (
        <EditorBox key={b.key} box={b} person={chips.find(c => c.key === b.personKey) || { key: b.personKey, name: personName(people.find(p => p.key === b.personKey), isTemplate), color: colorOf(b.personKey) }}
          people={chips} selected={selected === b.key} pageW={g.width} pageH={g.height} readOnly={!editable}
          onSelect={() => { setSelected(b.key); setActive(b.personKey); setPlacing(null) }}
          onChange={(patch, done) => changeBox(b.key, patch, done)} onDelete={() => deleteBox(b.key)} onDuplicate={() => duplicateBox(b.key)} />
      ))}
    </>
  )

  const peoplePanel = (
    <PeoplePanel people={people} isTemplate={isTemplate} selfSign={selfSign} orderMode={orderMode} active={active} boxes={boxes} editable={editable}
      meInList={meInList} colorOf={colorOf}
      onOrder={m => { setOrderMode(m); mark('meta') }} onActive={setActive} onChange={updatePerson} onAdd={() => addPerson()}
      onAddMe={() => { if (user) addPerson({ name: user.name || user.email, email: user.email }) }} onRemove={removePerson} onMove={movePerson} />
  )
  const boxesPanel = (
    <BoxesPanel active={activePerson ? { name: personName(activePerson, isTemplate), color: colorOf(activePerson.key) } : null} placing={placing} editable={editable}
      onPick={k => { setPlacing(p => p === k ? null : k); setSelected(null); if (mobile) setSheet('') }}
      onFind={() => { if (mobile) setSheet(''); void findBoxes() }} onAI={() => { if (mobile) setSheet(''); void askAI() }} finding={finding} ai={ai} count={boxes.length} />
  )

  return (
    <div className={`ed ${placing ? 'placing' : ''}`}>
      <header className="ed-top">
        <Link to={back} className="btn ghost icon-only" aria-label="Back" title="Back" onClick={() => { void flush() }}><Glyph name="back" size={18} /></Link>
        <img src="/favicon.svg" alt="" className="ed-logo" />
        <input className="ed-title bare" value={title} disabled={!editable} aria-label="Title" placeholder="Untitled"
          onChange={e => { setTitle(e.target.value); mark('meta') }} onBlur={() => { if (!title.trim()) setTitle(doc.title || 'Untitled') }} />
        <span className={`ed-save ${saveState}`} aria-live="polite">
          {saveState === 'error' ? <button type="button" className="link-btn" onClick={() => { dirty.current.meta = true; void flush() }}>Not saved — retry</button>
            : saveState === 'saved' ? <><Glyph name="check" size={13} /> Saved</>
            : saveState === 'email' ? 'Saved when every person has an email' : 'Saving…'}
        </span>
        <span className="spacer" />
        <AskButton />
        {editable && (
          <button type="button" className="btn primary ed-go" onClick={primary}>
            {isTemplate ? <><Glyph name="check" size={15} /> Done</> : selfSign ? <><Glyph name="pen" size={15} /> Next: sign</> : <><Glyph name="send" size={15} /> Send</>}
          </button>
        )}
      </header>

      {!editable && (
        <div className="ed-banner">This document was sent, so it can no longer be changed. <Link to={`/documents/${docId}`}>Open the document</Link></div>
      )}

      <div className={`ed-body ${wide ? 'wide' : ''} ${mobile ? 'phone' : ''}`}>
        {wide && (
          <nav className="ed-thumbs" aria-label="Pages">
            {doc.file.pages.map((_, i) => {
              const n = boxes.filter(b => b.page === i + 1).length
              return (
                <button key={i} type="button" className={`ed-thumb ${visiblePage === i + 1 ? 'on' : ''}`} onClick={() => scrollToSpot(main.current, i + 1)} aria-label={`Page ${i + 1}`}>
                  <PdfThumb url={pdfUrl} width={104} page={i + 1} />
                  <span className="ed-thumb-no">{i + 1}{n > 0 && <span className="ed-thumb-n">{n}</span>}</span>
                </button>
              )
            })}
          </nav>
        )}

        <main className="ed-main" ref={main}>
          {placing && (
            <div className="ed-placing" role="status">
              <span className="ed-dot" style={{ background: activePerson ? colorOf(activePerson.key) : undefined }} />
              <span className="grow">Tap where the {kindInfo(placing).label.toLowerCase()} for {placingFor} goes</span>
              <button type="button" className="btn sm" onClick={() => setPlacing(null)}>Cancel</button>
            </div>
          )}
          <PdfPages url={pdfUrl} pages={doc.file.pages} maxWidth={940} gutter={mobile ? 8 : 24} onLoaded={onPdf} onVisiblePage={setVisiblePage}
            overlay={overlay}
            onPageClick={(page, fx, fy, e) => {
              if (placing && editable) { placeAt(placing, page, fx, fy); if (!e.shiftKey) setPlacing(null) }
              else setSelected(null)
            }}
            onDropOnPage={(page, fx, fy, e) => { const k = e.dataTransfer.getData('text/x-sign-kind') as FieldKind; if (k && editable) placeAt(k, page, fx, fy) }} />
        </main>

        {!mobile && (
          <aside className="ed-side" aria-label="People and boxes">
            {!selfSign && peoplePanel}
            {selfSign && <div className="ed-sec"><h3>Signing it yourself</h3><p className="muted small">Place your boxes, then press <b>Next: sign</b> to fill them in. You get the signed PDF right after.</p></div>}
            {boxesPanel}
          </aside>
        )}
      </div>

      {mobile && editable && (
        <nav className="ed-bottom" aria-label="Editor">
          {!selfSign && (
            <button type="button" className="ed-bottom-btn" onClick={() => setSheet('people')}>
              <span className="ed-dot" style={{ background: activePerson ? colorOf(activePerson.key) : 'var(--faint)' }} />
              <span className="ellipsis">{activePerson ? personName(activePerson, isTemplate) : 'People'}</span>
              <span className="ed-bottom-n">{people.length}</span>
            </button>
          )}
          <button type="button" className="ed-bottom-btn go" onClick={() => setSheet('boxes')}><Glyph name="plus" size={16} /> Add a box</button>
        </nav>
      )}
      {mobile && sheet && (
        <Modal title={sheet === 'people' ? (isTemplate ? 'People (roles)' : 'Who it goes to') : 'Add a box'} onClose={() => setSheet('')} className="ed-sheet">
          {sheet === 'people' ? peoplePanel : boxesPanel}
        </Modal>
      )}

      {sendOpen && <SendPanel doc={doc} people={people} boxes={boxes} orderMode={orderMode} issues={issues} ai={ai}
        onOrder={m => { setOrderMode(m); mark('meta') }} flush={flush}
        onClose={() => setSendOpen(false)} onDone={() => nav(`/documents/${docId}`)} />}
    </div>
  )
}

// ---------- the people panel ----------

function PeoplePanel({ people, isTemplate, selfSign, orderMode, active, boxes, editable, meInList, colorOf, onOrder, onActive, onChange, onAdd, onAddMe, onRemove, onMove }: {
  people: PersonDraft[]; isTemplate: boolean; selfSign: boolean; orderMode: OrderMode; active: string; boxes: BoxDraft[]; editable: boolean; meInList: boolean
  colorOf: (k: string) => string
  onOrder: (m: OrderMode) => void; onActive: (k: string) => void; onChange: (k: string, p: Partial<PersonDraft>) => void
  onAdd: () => void; onAddMe: () => void; onRemove: (k: string) => void; onMove: (k: string, d: -1 | 1) => void
}) {
  const [more, setMore] = useState<string>('')
  const [removing, setRemoving] = useState<string>('')
  const acting = people.filter(p => p.role !== 'cc').length
  return (
    <section className="ed-sec" aria-label="People">
      <div className="ed-sec-head">
        <h3>{isTemplate ? 'People (roles)' : 'Who it goes to'}</h3>
        {acting > 1 && <Segmented size="sm" label="Order" value={orderMode} onChange={onOrder} options={[{ value: 'parallel', label: 'All at once' }, { value: 'sequential', label: 'In order' }]} />}
      </div>
      {acting > 1 && <p className="muted small ed-hint">{orderMode === 'sequential' ? 'Each person gets it after the one above has finished.' : 'Everyone gets it at the same time.'}</p>}
      {people.length === 0 && <p className="muted small ed-hint">{isTemplate ? 'Add the people this template is for, like “Client” and “Me”. You fill in who they are each time you use it.' : 'Add the people who sign, approve or get a copy.'}</p>}
      <ol className="ed-people">
        {people.map((p, i) => {
          const n = boxes.filter(b => b.personKey === p.key).length
          const open = more === p.key
          return (
            <li key={p.key} className={`ed-person ${active === p.key ? 'on' : ''}`} style={{ ['--pc' as string]: colorOf(p.key) }} onClick={() => onActive(p.key)}>
              <div className="ed-person-top">
                <span className="ed-person-dot" aria-hidden="true">{orderMode === 'sequential' && p.role !== 'cc' ? i + 1 : ''}</span>
                <div className="ed-role" onClick={e => e.stopPropagation()}>
                  <Select ariaLabel="What they do" value={p.role} disabled={!editable} onChange={v => onChange(p.key, { role: v as Role })}
                    options={ROLE_OPTIONS.map(o => ({ value: o.value, label: o.label, hint: o.hint }))} />
                </div>
                <span className="ed-person-n muted small" title="Boxes for this person">{p.role === 'signer' ? `${n} ${n === 1 ? 'box' : 'boxes'}` : ''}</span>
                {orderMode === 'sequential' && editable && <>
                  <button type="button" className="btn ghost icon-only xs" aria-label="Move up" disabled={i === 0} onClick={e => { e.stopPropagation(); onMove(p.key, -1) }}><Glyph name="up" size={14} /></button>
                  <button type="button" className="btn ghost icon-only xs" aria-label="Move down" disabled={i === people.length - 1} onClick={e => { e.stopPropagation(); onMove(p.key, 1) }}><Glyph name="down" size={14} /></button>
                </>}
                {editable && <button type="button" className="btn ghost icon-only xs" aria-label="Remove this person" title="Remove" onClick={e => { e.stopPropagation(); if (n) setRemoving(p.key); else onRemove(p.key) }}><Glyph name="x" size={14} /></button>}
              </div>
              {isTemplate && (
                <input className="ed-rolename" value={p.role_name} disabled={!editable} placeholder="What they are, e.g. Client" aria-label="What they are"
                  onChange={e => onChange(p.key, { role_name: e.target.value })} onClick={e => e.stopPropagation()} />
              )}
              <div onClick={e => e.stopPropagation()} onFocus={() => onActive(p.key)}>
                {editable ? <PeoplePicker name={p.name} email={p.email} placeholder={isTemplate ? 'Name (or leave empty)' : 'Name'} autoFocus={!p.name && !p.email && !isTemplate}
                  onChange={v => onChange(p.key, { name: v.name, email: v.email, contact_id: v.contact_id ?? p.contact_id })} />
                  : <p className="small">{p.name} <span className="muted">{p.email}</span></p>}
              </div>
              {!isTemplate && !selfSign && editable && p.role !== 'cc' && (
                <div className="ed-more" onClick={e => e.stopPropagation()}>
                  <button type="button" className="link-btn small" aria-expanded={open} onClick={() => setMore(open ? '' : p.key)}>
                    {open ? 'Fewer options' : 'More options'}{(p.has_access_code || p.verify_email) && !open ? ' · protected' : ''}
                  </button>
                  {open && (
                    <div className="ed-more-body">
                      <label className="ed-more-row">
                        <span><b>Access code</b><span className="muted small">A code you tell them yourself (by phone). They need it to open the link.</span></span>
                        <input type="text" placeholder={p.has_access_code && p.access_code === undefined ? 'Set — type to change' : 'No code'} value={p.access_code ?? ''} maxLength={32}
                          onChange={e => onChange(p.key, { access_code: e.target.value })} />
                      </label>
                      {p.has_access_code && <button type="button" className="link-btn small" onClick={() => onChange(p.key, { access_code: '' })}>Remove the code</button>}
                      <div className="ed-more-row">
                        <span><b>Email them a code first</b><span className="muted small">Proves the link was opened by whoever reads that inbox.</span></span>
                        <Switch checked={p.verify_email} onChange={v => onChange(p.key, { verify_email: v })} label="Email them a code first" />
                      </div>
                    </div>
                  )}
                </div>
              )}
            </li>
          )
        })}
      </ol>
      {editable && (
        <div className="ed-add">
          <button type="button" className="btn sm" onClick={onAdd}><Glyph name="plus" size={14} /> Add a person</button>
          {!isTemplate && !meInList && <button type="button" className="btn ghost sm" onClick={onAddMe}>Add me</button>}
        </div>
      )}
      {removing && (
        <Modal title="Remove this person?" size="sm" onClose={() => setRemoving('')} footer={<>
          <button type="button" className="btn" onClick={() => setRemoving('')}>Keep</button>
          <button type="button" className="btn danger" onClick={() => { onRemove(removing); setRemoving('') }}>Remove</button>
        </>}>
          <p>Their boxes on the pages are removed too.</p>
        </Modal>
      )}
    </section>
  )
}

// ---------- the boxes palette ----------

function BoxesPanel({ active, placing, editable, onPick, onFind, onAI, finding, ai, count }: {
  active: { name: string; color: string } | null; placing: FieldKind | null; editable: boolean
  onPick: (k: FieldKind) => void; onFind: () => void; onAI: () => void; finding: '' | 'find' | 'ai'; ai: { ready: boolean; detail: string }; count: number
}) {
  const fine = window.matchMedia('(pointer: fine)').matches
  return (
    <section className="ed-sec" aria-label="Boxes">
      <div className="ed-sec-head"><h3>Boxes</h3><span className="muted small">{count} placed</span></div>
      {active && <p className="ed-for small"><span className="ed-dot" style={{ background: active.color }} /> <span>For <b>{active.name}</b>. Pick one, then tap the page{fine ? ' — or drag it there' : ''}.</span></p>}
      <div className="ed-kinds">
        {FIELD_KINDS.map(k => (
          <button key={k.kind} type="button" className={`ed-kind ${placing === k.kind ? 'on' : ''}`} disabled={!editable} aria-pressed={placing === k.kind}
            draggable={editable && fine} onDragStart={e => { e.dataTransfer.setData('text/x-sign-kind', k.kind); e.dataTransfer.effectAllowed = 'copy' }}
            onClick={() => onPick(k.kind)} style={active ? { ['--pc' as string]: active.color } : undefined}>
            <Glyph name={k.icon} size={16} /><span>{k.label}</span>
          </button>
        ))}
      </div>
      <div className="ed-find">
        <button type="button" className="btn sm" disabled={!editable || !!finding} onClick={onFind}>
          <Glyph name="wand" size={14} /> {finding === 'find' ? 'Looking…' : 'Find where to sign'}
        </button>
        <button type="button" className="btn ghost sm" disabled={!editable || !!finding || !ai.ready} onClick={onAI} title={ai.ready ? 'AI reads the document and places the boxes' : ai.detail || 'AI is not set up (Settings → AI)'}>
          <Glyph name="sparkle" size={14} /> {finding === 'ai' ? 'Asking AI…' : 'Ask AI'}
        </button>
      </div>
      {!ai.ready && <p className="muted small ed-hint">Ask AI needs AI set up in Settings → AI.</p>}
    </section>
  )
}

// ---------- sending ----------

const EXPIRY = [{ value: '0', label: 'Never' }, { value: '7', label: '7 days' }, { value: '14', label: '14 days' }, { value: '30', label: '30 days' }, { value: '60', label: '60 days' }, { value: '90', label: '90 days' }]
const REMIND = [{ value: '0', label: 'No reminders' }, { value: '1', label: 'Every day' }, { value: '2', label: 'Every 2 days' }, { value: '3', label: 'Every 3 days' }, { value: '5', label: 'Every 5 days' }, { value: '7', label: 'Every week' }]

function SendPanel({ doc, people, boxes, orderMode, issues, ai, onOrder, flush, onClose, onDone }: {
  doc: Doc; people: PersonDraft[]; boxes: BoxDraft[]; orderMode: OrderMode; issues: string[]; ai: { ready: boolean; detail: string }
  onOrder: (m: OrderMode) => void; flush: () => Promise<boolean>; onClose: () => void; onDone: () => void
}) {
  const { toast } = useToast()
  const [message, setMessage] = useState(doc.message)
  const days0 = doc.expires_at ? Math.max(1, Math.round((Date.parse(doc.expires_at) - Date.now()) / 86400000)) : 0
  const [expiry, setExpiry] = useState(String(nearest(days0, [0, 7, 14, 30, 60, 90])))
  const [remind, setRemind] = useState(String(nearest(doc.remind_every, [0, 1, 2, 3, 5, 7])))
  const [cert, setCert] = useState(doc.certificate)
  const [busy, setBusy] = useState(false)
  const [writing, setWriting] = useState(false)
  const [result, setResult] = useState<SendResult | null>(null)
  const acting = people.filter(p => p.role !== 'cc')

  const write = async () => {
    setWriting(true)
    try {
      await flush()
      const r = await api.post<{ message: string }>(`${V1}/documents/${doc.id}/message`, {})
      setMessage(r.message)
    } catch (e) { toast(`AI: ${errText(e)}`, 'err') } finally { setWriting(false) }
  }

  const send = async () => {
    setBusy(true)
    try {
      if (!(await flush())) return
      const days = Number(expiry)
      const expires_at = days > 0 ? endOfDay(days) : ''
      await api.put(`${V1}/documents/${doc.id}`, { message: message.trim(), expires_at, remind_every: Number(remind), certificate: cert, order_mode: orderMode })
      const r = await api.post<SendResult>(`${V1}/documents/${doc.id}/send`, { message: message.trim() })
      setResult(r)
    } catch (e) { toast(errText(e), 'err') } finally { setBusy(false) }
  }

  if (result) {
    const byId = new Map(result.document.recipients.map(r => [r.id, r]))
    const emailed = result.emails.filter(e => e.sent).length
    return (
      <Modal title="Sent" onClose={onDone} footer={<button type="button" className="btn primary" onClick={onDone}>Open the document</button>}>
        <p className="ed-sent-lead">{emailed === result.emails.length && emailed > 0 ? 'Everyone got an email with their link.'
          : emailed > 0 ? 'Some emails did not go out. Copy those links and send them yourself.'
          : 'No emails went out. Copy each link below and send it yourself (a message, WhatsApp…).'}</p>
        <ul className="ed-sent">
          {result.emails.map(e => {
            const r = byId.get(e.recipient_id)
            return (
              <li key={e.recipient_id}>
                <span className={`ed-sent-ico ${e.sent ? 'ok' : 'no'}`}><Glyph name={e.sent ? 'check' : 'link'} size={14} /></span>
                <span className="grow"><b>{r?.name || r?.email}</b> <span className="muted small">{r?.email}</span>
                  <span className="muted small ed-sent-why">{e.sent ? 'Emailed' : e.error ? `Not emailed: ${e.error}` : 'Gets it when it is their turn'}</span></span>
                {r?.link && <button type="button" className="btn sm" onClick={async () => toast(await copyText(r.link) ? 'Link copied' : 'Could not copy', 'ok')}><Glyph name="copy" size={14} /> Copy link</button>}
              </li>
            )
          })}
        </ul>
      </Modal>
    )
  }

  return (
    <Modal title={`Send “${doc.title || 'Untitled'}”`} onClose={onClose} size="lg" footer={<>
      <button type="button" className="btn" onClick={onClose}>Back to editing</button>
      <button type="button" className="btn primary" disabled={busy || issues.length > 0} onClick={send}>
        <Glyph name="send" size={15} /> {busy ? 'Sending…' : `Send to ${acting.length} ${acting.length === 1 ? 'person' : 'people'}`}
      </button>
    </>}>
      {issues.length > 0 && (
        <div className="ed-issues" role="alert">
          <b>Before sending:</b>
          <ul>{issues.map(i => <li key={i}>{i}</li>)}</ul>
        </div>
      )}
      <div className="ed-send-people">
        {people.map((p, i) => (
          <span key={p.key} className="ed-send-person" style={{ ['--pc' as string]: recipientColor(i) }}>
            {orderMode === 'sequential' && p.role !== 'cc' && <b>{i + 1}.</b>} {p.name || p.email || '—'} <span className="muted small">{roleLabel(p.role).toLowerCase()}{p.role === 'signer' ? ` · ${boxes.filter(b => b.personKey === p.key).length} boxes` : ''}</span>
          </span>
        ))}
      </div>
      <label className="ed-field">
        <span className="ed-field-label">Message <span className="muted small">(in the email, optional)</span></span>
        <textarea rows={4} value={message} onChange={e => setMessage(e.target.value)} placeholder="Hi, please sign this when you have a moment. Thanks!" maxLength={2000} />
      </label>
      <div className="ed-write">
        <button type="button" className="btn ghost sm" disabled={!ai.ready || writing} onClick={write} title={ai.ready ? '' : ai.detail || 'AI is not set up (Settings → AI)'}>
          <Glyph name="sparkle" size={14} /> {writing ? 'Writing…' : 'Write it for me'}
        </button>
      </div>
      <div className="ed-send-grid">
        {acting.length > 1 && (
          <div className="ed-field">
            <span className="ed-field-label">Order</span>
            <Segmented value={orderMode} onChange={onOrder} label="Order" options={[{ value: 'parallel', label: 'All at once' }, { value: 'sequential', label: 'One after another' }]} />
          </div>
        )}
        <div className="ed-field">
          <span className="ed-field-label">The links work for</span>
          <Select ariaLabel="The links work for" value={expiry} onChange={setExpiry} options={EXPIRY} />
        </div>
        <div className="ed-field">
          <span className="ed-field-label">Reminders</span>
          <Select ariaLabel="Reminders" value={remind} onChange={setRemind} options={REMIND} />
        </div>
      </div>
      <div className="ed-cert">
        <span><b>Add the signing certificate</b><span className="muted small">A last page saying who signed when, from where — the proof that goes with the signatures.</span></span>
        <Switch checked={cert} onChange={setCert} label="Add the signing certificate" />
      </div>
    </Modal>
  )
}

// ---------- helpers ----------

function personName(p: PersonDraft | undefined, isTemplate: boolean): string {
  if (!p) return 'Someone'
  if (isTemplate) return p.role_name || p.name || 'Someone'
  return p.name || p.email || 'New person'
}

function checkReady(people: PersonDraft[], boxes: BoxDraft[], isTemplate: boolean, selfSign: boolean): string[] {
  const out: string[] = []
  const acting = people.filter(p => p.role !== 'cc')
  if (!acting.length) out.push(isTemplate ? 'Add at least one person (role).' : 'Add at least one person who signs, approves or reads it.')
  const seen = new Set<string>()
  for (const p of people) {
    const who = isTemplate ? (p.role_name || p.name || 'someone') : (p.name || p.email || 'someone')
    if (isTemplate) {
      if (!p.role_name.trim() && !p.name.trim()) out.push('Give every person a role name, like “Client”.')
    } else {
      if (!EMAIL.test(p.email.trim())) out.push(`${p.name || 'Someone'} needs an email address.`)
      const e = p.email.trim().toLowerCase()
      if (e && seen.has(e)) out.push(`${e} is in the list twice.`)
      seen.add(e)
    }
    const n = boxes.filter(b => b.personKey === p.key).length
    if (p.role === 'signer' && n === 0) out.push(selfSign ? 'Place at least one box to fill in (a signature).' : `${who} signs but has no box yet — place a signature for them.`)
    if (p.role !== 'signer' && n > 0) out.push(`${who} ${roleLabel(p.role).toLowerCase()} only, but has boxes. Remove them or make them sign.`)
  }
  return [...new Set(out)]
}

/** Give new people and boxes the ids the server made, by matching what was sent. */
function matchPeople(drafts: PersonDraft[], input: RecipientInput[], saved: Recipient[], ids: Map<string, number>) {
  const used = new Set<number>()
  drafts.forEach((_, i) => { const id = input[i]!.id; if (id && saved.some(r => r.id === id)) used.add(id) })
  drafts.forEach((p, i) => {
    const inp = input[i]!
    if (inp.id && used.has(inp.id)) return
    const free = saved.filter(r => !used.has(r.id))
    const m = free.find(r => r.position === inp.position && r.email === inp.email && r.name === inp.name)
      || free.find(r => r.email && r.email === inp.email)
      || free.find(r => r.position === inp.position && r.role_name === inp.role_name)
      || free.find(r => r.position === inp.position)
      || free[0]
    if (m) { used.add(m.id); ids.set(p.key, m.id) }
  })
}

function matchBoxes(drafts: BoxDraft[], input: FieldInput[], saved: Field[], ids: Map<string, number>) {
  const used = new Set<number>()
  drafts.forEach((_, i) => { const id = input[i]!.id; if (id && saved.some(f => f.id === id)) used.add(id) })
  drafts.forEach((b, i) => {
    const inp = input[i]!
    if (inp.id && used.has(inp.id)) return
    const free = saved.filter(f => !used.has(f.id))
    const m = free.find(f => f.page === inp.page && f.kind === inp.kind && Math.abs(f.x - inp.x) < 1e-3 && Math.abs(f.y - inp.y) < 1e-3)
      || free.find(f => f.page === inp.page && f.kind === inp.kind)
    if (m) { used.add(m.id); ids.set(b.key, m.id) }
  })
}

const round = (v: number) => Math.round(v * 100000) / 100000
const nearest = (v: number, opts: number[]) => opts.reduce((a, b) => Math.abs(b - v) < Math.abs(a - v) ? b : a, opts[0]!)
function endOfDay(days: number): string {
  const d = new Date()
  d.setDate(d.getDate() + days)
  d.setHours(23, 59, 0, 0)
  return d.toISOString()
}
function errText(e: unknown): string {
  if (e instanceof ApiError) return e.message
  return (e as Error)?.message || String(e)
}
