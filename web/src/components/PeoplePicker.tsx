// Name + email with suggestions: people you sent to before, your Pocket
// Contacts and the people on this box (GET /people?q=).
import { useEffect, useId, useRef, useState } from 'react'
import { api, V1 } from '../lib/api'
import type { Person } from '../lib/types'
import { Avatar, useDebounce } from './ui'

const SOURCE: Record<Person['source'], string> = { recent: 'Sent before', contacts: 'Contacts', box: 'On this box' }

export default function PeoplePicker({ name, email, onChange, placeholder, autoFocus }: {
  name: string
  email: string
  onChange: (p: { name: string; email: string; contact_id?: number }) => void
  placeholder?: string
  autoFocus?: boolean
}) {
  const [focus, setFocus] = useState<'' | 'name' | 'email'>('')
  const [items, setItems] = useState<Person[]>([])
  const [active, setActive] = useState(0)
  const [open, setOpen] = useState(false)
  const wrap = useRef<HTMLDivElement>(null)
  const listId = useId()
  const q = useDebounce(focus === 'email' ? email : focus === 'name' ? name : '', 220)

  useEffect(() => {
    const term = q.trim()
    if (!focus || term.length < 1) { setItems([]); return }
    let live = true
    api.get<Person[]>(`${V1}/people?q=${encodeURIComponent(term)}`)
      .then(r => { if (live) { setItems((r || []).slice(0, 8)); setActive(0) } })
      .catch(() => { if (live) setItems([]) })
    return () => { live = false }
  }, [q, focus])

  useEffect(() => {
    if (!open) return
    const h = (e: PointerEvent) => { if (!wrap.current?.contains(e.target as Node)) setOpen(false) }
    document.addEventListener('pointerdown', h, true)
    return () => document.removeEventListener('pointerdown', h, true)
  }, [open])

  const pick = (p: Person) => {
    onChange({ name: p.name || name, email: p.email, contact_id: p.contact_id })
    setOpen(false)
    setItems([])
  }

  const onKey = (e: React.KeyboardEvent) => {
    if (!open || items.length === 0) return
    if (e.key === 'ArrowDown') { e.preventDefault(); setActive(a => (a + 1) % items.length) }
    else if (e.key === 'ArrowUp') { e.preventDefault(); setActive(a => (a - 1 + items.length) % items.length) }
    else if (e.key === 'Enter') { e.preventDefault(); pick(items[active]) }
    else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); setOpen(false) }
  }

  const show = open && items.length > 0
  return (
    <div className="people-picker" ref={wrap}>
      <div className="pp-inputs">
        <input
          type="text" value={name} placeholder={placeholder || 'Name'} autoFocus={autoFocus} autoComplete="off"
          aria-label="Name" aria-autocomplete="list" aria-controls={listId} aria-expanded={show}
          onFocus={() => { setFocus('name'); setOpen(true) }}
          onChange={e => { onChange({ name: e.target.value, email }); setOpen(true) }}
          onKeyDown={onKey}
        />
        <input
          type="email" value={email} placeholder="Email" autoComplete="off" inputMode="email"
          aria-label="Email" aria-autocomplete="list" aria-controls={listId} aria-expanded={show}
          onFocus={() => { setFocus('email'); setOpen(true) }}
          onChange={e => { onChange({ name, email: e.target.value.trim() }); setOpen(true) }}
          onKeyDown={onKey}
        />
      </div>
      {show && (
        <ul className="pp-list" id={listId} role="listbox">
          {items.map((p, i) => (
            <li key={`${p.source}:${p.email}`} role="option" aria-selected={i === active}
              className={i === active ? 'active' : ''}
              onPointerDown={e => { e.preventDefault(); pick(p) }}
              onMouseEnter={() => setActive(i)}>
              <Avatar name={p.name} email={p.email} size={26} />
              <span className="pp-who"><b className="ellipsis">{p.name || p.email}</b>{p.name && <span className="muted small ellipsis">{p.email}</span>}</span>
              <span className={`pp-src src-${p.source}`}>{SOURCE[p.source]}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
