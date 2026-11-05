// One box in the editor: drag to move, the corner to resize, a small bar
// above it when selected (who it is for, required, label, copy, remove).
import { useRef, useState } from 'react'
import { Glyph } from './glyphs'
import { fitInPage, kindInfo } from '../../lib/fields'
import type { FieldKind } from '../../lib/types'

export interface BoxDraft {
  key: string
  personKey: string
  kind: FieldKind
  page: number
  x: number
  y: number
  w: number
  h: number
  required: boolean
  label: string
}

export interface PersonChip { key: string; name: string; color: string }

interface Props {
  box: BoxDraft
  person: PersonChip | undefined
  people: PersonChip[]
  selected: boolean
  pageW: number
  pageH: number
  readOnly?: boolean
  onSelect: () => void
  onChange: (patch: Partial<BoxDraft>, done: boolean) => void
  onDelete: () => void
  onDuplicate: () => void
}

const TEXTY: FieldKind[] = ['text', 'name', 'email', 'company', 'title']

export default function EditorBox({ box, person, people, selected, pageW, pageH, readOnly, onSelect, onChange, onDelete, onDuplicate }: Props) {
  const drag = useRef<{ mode: 'move' | 'size'; sx: number; sy: number; b: BoxDraft; moved: boolean } | null>(null)
  const [labelEdit, setLabelEdit] = useState(false)
  const color = person?.color || '#888'
  const info = kindInfo(box.kind)

  const start = (mode: 'move' | 'size') => (e: React.PointerEvent) => {
    if (readOnly) return
    if (e.button !== 0 && e.pointerType === 'mouse') return
    e.stopPropagation()
    e.preventDefault()
    ;(e.currentTarget as HTMLElement).setPointerCapture(e.pointerId)
    drag.current = { mode, sx: e.clientX, sy: e.clientY, b: { ...box }, moved: false }
    if (!selected) onSelect()
  }
  const move = (e: React.PointerEvent) => {
    const d = drag.current
    if (!d) return
    const dx = (e.clientX - d.sx) / pageW, dy = (e.clientY - d.sy) / pageH
    if (!d.moved && Math.hypot(e.clientX - d.sx, e.clientY - d.sy) < 3) return
    d.moved = true
    if (d.mode === 'move') onChange(fitInPage({ ...d.b, x: d.b.x + dx, y: d.b.y + dy }), false)
    else {
      const minW = 12 / pageW, minH = 10 / pageH
      onChange(fitInPage({ ...d.b, w: Math.max(minW, Math.min(1 - d.b.x, d.b.w + dx)), h: Math.max(minH, Math.min(1 - d.b.y, d.b.h + dy)) }), false)
    }
  }
  const end = () => {
    const d = drag.current
    drag.current = null
    if (d?.moved) onChange({}, true)
  }

  const hPx = box.h * pageH
  const below = box.y < 0.07
  const rightAlign = box.x > 0.55
  return (
    <div className={`ebox ${selected ? 'sel' : ''} ${readOnly ? 'ro' : ''} k-${box.kind}`}
      style={{ left: `${box.x * 100}%`, top: `${box.y * 100}%`, width: `${box.w * 100}%`, height: `${box.h * 100}%`, ['--pc' as string]: color }}
      onClick={e => { e.stopPropagation(); if (!readOnly) onSelect() }}
      onPointerDown={start('move')} onPointerMove={move} onPointerUp={end} onPointerCancel={end}
      role="button" tabIndex={readOnly ? -1 : 0} aria-label={`${info.label} for ${person?.name || 'someone'}${box.required ? '' : ' (optional)'}`}
      aria-pressed={selected}>
      <span className="ebox-label" style={{ fontSize: Math.max(8, Math.min(13, hPx * 0.42)) }}>
        {box.kind === 'checkbox' ? '' : box.label || info.hint}
      </span>
      {box.required && box.kind !== 'checkbox' && <span className="ebox-req" aria-hidden="true">*</span>}
      {selected && !readOnly && <>
        <span className="ebox-size" onPointerDown={start('size')} aria-hidden="true" />
        <div className={`ebox-bar ${below ? 'below' : ''} ${rightAlign ? 'right' : ''}`} onPointerDown={e => e.stopPropagation()} onClick={e => e.stopPropagation()}>
          {people.length > 1 && (
            <span className="ebox-people" role="radiogroup" aria-label="Who fills it in">
              {people.map(p => <button key={p.key} type="button" role="radio" aria-checked={p.key === box.personKey} title={p.name} className={`ebox-dot ${p.key === box.personKey ? 'on' : ''}`} style={{ background: p.color }} onClick={() => onChange({ personKey: p.key }, true)} />)}
            </span>
          )}
          {box.kind !== 'checkbox' && box.kind !== 'date' && (
            <button type="button" className={`ebox-chip ${box.required ? 'on' : ''}`} title={box.required ? 'They must fill it in' : 'They may leave it empty'} onClick={() => onChange({ required: !box.required }, true)}>
              {box.required ? 'Required' : 'Optional'}
            </button>
          )}
          {TEXTY.includes(box.kind) && (labelEdit
            ? <input className="ebox-label-in" autoFocus defaultValue={box.label} placeholder={info.hint} maxLength={60}
                onBlur={e => { onChange({ label: e.target.value.trim() }, true); setLabelEdit(false) }}
                onKeyDown={e => { if (e.key === 'Enter') (e.target as HTMLInputElement).blur(); if (e.key === 'Escape') setLabelEdit(false); e.stopPropagation() }} />
            : <button type="button" className="ebox-btn" title="Hint shown in the box" aria-label="Hint shown in the box" onClick={() => setLabelEdit(true)}><Glyph name="text" size={14} /></button>)}
          <button type="button" className="ebox-btn" title="Copy (Ctrl+D)" aria-label="Copy this box" onClick={onDuplicate}><Glyph name="dup" size={14} /></button>
          <button type="button" className="ebox-btn danger" title="Remove (Delete)" aria-label="Remove this box" onClick={onDelete}><Glyph name="trash" size={14} /></button>
        </div>
      </>}
    </div>
  )
}
