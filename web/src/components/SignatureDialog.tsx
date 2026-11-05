// Make a signature or initials: draw it with a finger or mouse, type it in a
// handwriting font, or upload a picture of it. The result is a tight, transparent PNG.
import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { Modal, Segmented } from './ui'
import { Glyph } from './pdf/glyphs'
import type { SavedSignature } from '../lib/types'
import '../styles/editor.css'

export interface SignatureResult { data: string; method: 'draw' | 'type' | 'upload'; typed_text: string; font: string; save: boolean }

interface Props {
  kind: 'signature' | 'initials'
  name: string
  saved?: SavedSignature | null
  allowSave?: boolean
  onDone: (r: SignatureResult) => void
  onClose: () => void
}

export const SIGN_FONTS = [
  { id: 'dancing', family: '"PS Dancing", "Segoe Script", cursive', label: 'Flowing' },
  { id: 'vibes', family: '"PS Great Vibes", "Brush Script MT", cursive', label: 'Elegant' },
  { id: 'sacramento', family: '"PS Sacramento", "Lucida Handwriting", cursive', label: 'Thin' },
  { id: 'caveat', family: '"PS Caveat", "Bradley Hand", cursive', label: 'Casual' },
]

const INKS = [
  { id: 'black', color: '#16181d', label: 'Black' },
  { id: 'blue', color: '#1f3a93', label: 'Blue' },
]

type Pt = { x: number; y: number; t: number; p: number }
type Stroke = Pt[]

export function initialsOf(name: string): string {
  return name.trim().split(/[\s.-]+/).filter(Boolean).slice(0, 3).map(s => s[0]!.toUpperCase()).join('')
}

export default function SignatureDialog({ kind, name, saved, allowSave, onDone, onClose }: Props) {
  const [tab, setTab] = useState<'draw' | 'type' | 'upload'>(saved ? (saved.method === 'upload' ? 'upload' : saved.method) : 'draw')
  const [ink, setInk] = useState<string>('black')
  const [strokes, setStrokes] = useState<Stroke[]>([])
  const [typed, setTyped] = useState(kind === 'initials' ? initialsOf(name) : name)
  const [font, setFont] = useState(saved?.font || SIGN_FONTS[0]!.id)
  const [upload, setUpload] = useState<string>('')
  const [save, setSave] = useState(!!allowSave && !saved)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const inkColor = INKS.find(i => i.id === ink)!.color
  const what = kind === 'initials' ? 'initials' : 'signature'

  const ready = tab === 'draw' ? strokes.length > 0 : tab === 'type' ? typed.trim().length > 0 : !!upload

  const finish = async () => {
    setBusy(true); setErr('')
    try {
      let data = ''
      if (tab === 'draw') data = strokesToPNG(strokes, inkColor, kind)
      else if (tab === 'type') data = await typedToPNG(typed.trim(), SIGN_FONTS.find(f => f.id === font)!.family, inkColor, kind)
      else data = upload
      if (!data) { setErr(`Nothing to use yet — ${tab === 'draw' ? 'draw your ' + what : tab === 'type' ? 'type your name' : 'pick a picture'}.`); return }
      onDone({ data, method: tab, typed_text: tab === 'type' ? typed.trim() : '', font: tab === 'type' ? font : '', save: !!allowSave && save })
    } catch (e) {
      setErr((e as Error).message || 'That did not work. Try again.')
    } finally { setBusy(false) }
  }

  return (
    <Modal title={kind === 'initials' ? 'Your initials' : 'Your signature'} onClose={onClose} className="sigdlg" footer={<>
      {allowSave && <label className="sig-save"><input type="checkbox" checked={save} onChange={e => setSave(e.target.checked)} /> Save for next time</label>}
      <span className="spacer" />
      <button type="button" className="btn" onClick={onClose}>Cancel</button>
      <button type="button" className="btn primary" disabled={!ready || busy} onClick={finish}>{kind === 'initials' ? 'Use these initials' : 'Use this signature'}</button>
    </>}>
      {saved && (
        <button type="button" className="sig-saved" onClick={() => onDone({ data: saved.data, method: saved.method, typed_text: saved.typed_text, font: saved.font, save: false })}>
          <img src={saved.data} alt={`Your saved ${what}`} />
          <span><b>Use my saved {what}</b><span className="muted small">The one you saved before</span></span>
        </button>
      )}
      <div className="sig-tabs">
        <Segmented value={tab} onChange={v => { setTab(v); setErr('') }} label="How" options={[
          { value: 'draw', label: <><Glyph name="pen" size={14} /> Draw</> },
          { value: 'type', label: <><Glyph name="text" size={14} /> Type</> },
          { value: 'upload', label: <><Glyph name="upload" size={14} /> Upload</> },
        ]} />
        {tab !== 'upload' && (
          <div className="sig-inks" role="radiogroup" aria-label="Ink">
            {INKS.map(i => <button key={i.id} type="button" role="radio" aria-checked={ink === i.id} title={i.label} aria-label={`${i.label} ink`} className={`sig-ink ${ink === i.id ? 'on' : ''}`} style={{ background: i.color }} onClick={() => setInk(i.id)} />)}
          </div>
        )}
      </div>

      {tab === 'draw' && <DrawPad kind={kind} strokes={strokes} setStrokes={setStrokes} color={inkColor} />}

      {tab === 'type' && (
        <div className="sig-type">
          <input value={typed} onChange={e => setTyped(e.target.value)} placeholder={kind === 'initials' ? 'Your initials' : 'Your full name'} aria-label={kind === 'initials' ? 'Your initials' : 'Your full name'} maxLength={kind === 'initials' ? 6 : 60} />
          <div className="sig-fonts" role="radiogroup" aria-label="Style">
            {SIGN_FONTS.map(f => (
              <button key={f.id} type="button" role="radio" aria-checked={font === f.id} className={`sig-font ${font === f.id ? 'on' : ''}`} onClick={() => setFont(f.id)}>
                <span className="sig-font-sample" style={{ fontFamily: f.family, color: inkColor }}>{typed.trim() || (kind === 'initials' ? 'AB' : 'Your name')}</span>
                <span className="sig-font-label muted small">{f.label}</span>
              </button>
            ))}
          </div>
        </div>
      )}

      {tab === 'upload' && <UploadPad value={upload} onChange={setUpload} onError={setErr} />}

      {err && <p className="sig-err" role="alert">{err}</p>}
      <p className="muted small sig-legal">Your {what} {kind === 'initials' ? 'go' : 'goes'} only on this document{allowSave && save ? ', and stay in your account for next time' : ''}.</p>
    </Modal>
  )
}

// ---------- drawing ----------

function DrawPad({ kind, strokes, setStrokes, color }: { kind: 'signature' | 'initials'; strokes: Stroke[]; setStrokes: (f: (s: Stroke[]) => Stroke[]) => void; color: string }) {
  const wrap = useRef<HTMLDivElement>(null)
  const canvas = useRef<HTMLCanvasElement>(null)
  const current = useRef<Stroke | null>(null)
  const [w, setW] = useState(0)
  const ratio = kind === 'initials' ? 0.5 : 0.36
  const h = Math.round(Math.max(150, Math.min(260, w * ratio)))

  useLayoutEffect(() => {
    const el = wrap.current!
    const ro = new ResizeObserver(() => setW(el.clientWidth))
    ro.observe(el)
    setW(el.clientWidth)
    return () => ro.disconnect()
  }, [])

  const redraw = () => {
    const c = canvas.current
    if (!c || !w) return
    const dpr = Math.min(window.devicePixelRatio || 1, 3)
    if (c.width !== Math.round(w * dpr)) { c.width = Math.round(w * dpr); c.height = Math.round(h * dpr) }
    const ctx = c.getContext('2d')!
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
    ctx.clearRect(0, 0, w, h)
    for (const s of strokes) drawStroke(ctx, s, w, h, color, 1)
    if (current.current) drawStroke(ctx, current.current, w, h, color, 1)
  }
  useEffect(redraw) // eslint-disable-line react-hooks/exhaustive-deps

  const point = (e: React.PointerEvent): Pt => {
    const r = canvas.current!.getBoundingClientRect()
    return { x: (e.clientX - r.left) / r.width, y: (e.clientY - r.top) / r.height, t: e.timeStamp, p: e.pointerType === 'pen' && e.pressure > 0 ? e.pressure : 0.5 }
  }
  const down = (e: React.PointerEvent) => {
    if (e.button !== 0 && e.pointerType === 'mouse') return
    e.preventDefault()
    canvas.current!.setPointerCapture(e.pointerId)
    current.current = [point(e)]
    redraw()
  }
  const move = (e: React.PointerEvent) => {
    if (!current.current) return
    e.preventDefault()
    const evs = (e.nativeEvent as PointerEvent).getCoalescedEvents?.() || [e.nativeEvent]
    const r = canvas.current!.getBoundingClientRect()
    for (const ev of evs) current.current.push({ x: (ev.clientX - r.left) / r.width, y: (ev.clientY - r.top) / r.height, t: ev.timeStamp, p: ev.pointerType === 'pen' && ev.pressure > 0 ? ev.pressure : 0.5 })
    redraw()
  }
  const up = () => {
    const s = current.current
    current.current = null
    if (s && s.length) setStrokes(all => [...all, s.length === 1 ? [s[0]!, { ...s[0]!, x: s[0]!.x + 0.002 }] : s])
  }

  return (
    <div className="sig-draw" ref={wrap}>
      <canvas ref={canvas} style={{ width: w || '100%', height: h }} className="sig-canvas" aria-label={`Draw your ${kind === 'initials' ? 'initials' : 'signature'} here`}
        onPointerDown={down} onPointerMove={move} onPointerUp={up} onPointerCancel={up} onLostPointerCapture={up} />
      <div className="sig-line" aria-hidden="true"><span>✕</span></div>
      {!strokes.length && <div className="sig-placeholder" aria-hidden="true">Draw your {kind === 'initials' ? 'initials' : 'signature'} here</div>}
      <div className="sig-draw-tools">
        <button type="button" className="btn ghost sm" disabled={!strokes.length} onClick={() => setStrokes(s => s.slice(0, -1))}><Glyph name="undo" size={14} /> Undo</button>
        <button type="button" className="btn ghost sm" disabled={!strokes.length} onClick={() => setStrokes(() => [])}><Glyph name="eraser" size={14} /> Clear</button>
      </div>
    </div>
  )
}

/** One stroke with a width that follows the speed (fast = thinner), drawn
 *  as smooth curves through the midpoints. */
function drawStroke(ctx: CanvasRenderingContext2D, s: Stroke, w: number, h: number, color: string, scale: number) {
  if (!s.length) return
  const base = Math.max(1.6, Math.min(3.4, w / 220)) * scale
  ctx.strokeStyle = color
  ctx.fillStyle = color
  ctx.lineCap = 'round'
  ctx.lineJoin = 'round'
  const P = s.map(p => ({ x: p.x * w, y: p.y * h, t: p.t, p: p.p }))
  let width = base
  for (let i = 1; i < P.length; i++) {
    const a = P[i - 1]!, b = P[i]!
    const dt = Math.max(1, b.t - a.t)
    const v = Math.hypot(b.x - a.x, b.y - a.y) / dt / scale // px per ms
    const target = base * (0.55 + 0.9 * (b.p || 0.5)) * Math.max(0.45, Math.min(1.25, 1.25 - v * 0.35))
    width = width * 0.7 + target * 0.3
    const m1 = i > 1 ? { x: (P[i - 2]!.x + a.x) / 2, y: (P[i - 2]!.y + a.y) / 2 } : a
    const m2 = { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 }
    ctx.lineWidth = width
    ctx.beginPath()
    ctx.moveTo(m1.x, m1.y)
    ctx.quadraticCurveTo(a.x, a.y, m2.x, m2.y)
    ctx.stroke()
  }
  const last = P[P.length - 1]!
  ctx.lineWidth = width
  ctx.beginPath()
  ctx.moveTo((P[Math.max(0, P.length - 2)]!.x + last.x) / 2, (P[Math.max(0, P.length - 2)]!.y + last.y) / 2)
  ctx.lineTo(last.x, last.y)
  ctx.stroke()
}

function strokesToPNG(strokes: Stroke[], color: string, kind: 'signature' | 'initials'): string {
  if (!strokes.length) return ''
  // draw big, then trim and shrink
  const W = 1200, H = Math.round(W * (kind === 'initials' ? 0.5 : 0.36))
  const c = document.createElement('canvas')
  c.width = W; c.height = H
  const ctx = c.getContext('2d')!
  for (const s of strokes) drawStroke(ctx, s, W, H, color, 2.2)
  return trimToPNG(c, kind)
}

async function typedToPNG(text: string, family: string, color: string, kind: 'signature' | 'initials'): Promise<string> {
  const size = 140
  const fontSpec = `${size}px ${family}`
  try { await document.fonts.load(fontSpec, text) } catch { /* fall back to whatever is there */ }
  const c = document.createElement('canvas')
  const ctx = c.getContext('2d')!
  ctx.font = fontSpec
  const m = ctx.measureText(text)
  c.width = Math.ceil(m.width + size * 0.8)
  c.height = Math.ceil(size * 1.9)
  const ctx2 = c.getContext('2d')!
  ctx2.font = fontSpec
  ctx2.fillStyle = color
  ctx2.textBaseline = 'alphabetic'
  ctx2.fillText(text, size * 0.4, size * 1.25)
  return trimToPNG(c, kind)
}

/** Crop to what is drawn (plus a little air), shrink to at most 600×220. */
function trimToPNG(c: HTMLCanvasElement, kind: 'signature' | 'initials'): string {
  const ctx = c.getContext('2d')!
  const { width: W, height: H } = c
  const d = ctx.getImageData(0, 0, W, H).data
  let x0 = W, y0 = H, x1 = -1, y1 = -1
  for (let y = 0; y < H; y++) {
    for (let x = 0; x < W; x++) {
      if (d[(y * W + x) * 4 + 3]! > 16) {
        if (x < x0) x0 = x
        if (x > x1) x1 = x
        if (y < y0) y0 = y
        if (y > y1) y1 = y
      }
    }
  }
  if (x1 < 0) return ''
  const pad = Math.round(Math.max(x1 - x0, y1 - y0) * 0.04) + 4
  x0 = Math.max(0, x0 - pad); y0 = Math.max(0, y0 - pad); x1 = Math.min(W - 1, x1 + pad); y1 = Math.min(H - 1, y1 + pad)
  const cw = x1 - x0 + 1, ch = y1 - y0 + 1
  const maxW = kind === 'initials' ? 300 : 600, maxH = kind === 'initials' ? 180 : 220
  const k = Math.min(1, maxW / cw, maxH / ch)
  const out = document.createElement('canvas')
  out.width = Math.max(1, Math.round(cw * k)); out.height = Math.max(1, Math.round(ch * k))
  const o = out.getContext('2d')!
  o.imageSmoothingQuality = 'high'
  o.drawImage(c, x0, y0, cw, ch, 0, 0, out.width, out.height)
  return out.toDataURL('image/png')
}

// ---------- upload ----------

function UploadPad({ value, onChange, onError }: { value: string; onChange: (v: string) => void; onError: (m: string) => void }) {
  const input = useRef<HTMLInputElement>(null)
  const [over, setOver] = useState(false)
  const take = async (f: File | undefined) => {
    if (!f) return
    if (!f.type.startsWith('image/')) { onError('Pick a picture (PNG, JPG…) of your signature.'); return }
    if (f.size > 12 * 1024 * 1024) { onError('That picture is too big (over 12 MB).'); return }
    try { onChange(await imageToSignature(f)); onError('') } catch (e) { onError((e as Error).message) }
  }
  return (
    <div className={`sig-upload ${over ? 'over' : ''}`} onDragOver={e => { e.preventDefault(); setOver(true) }} onDragLeave={() => setOver(false)}
      onDrop={e => { e.preventDefault(); setOver(false); void take(e.dataTransfer.files[0]) }}>
      {value ? <img src={value} alt="Your signature" className="sig-upload-img" /> : (
        <div className="sig-upload-empty">
          <Glyph name="upload" size={22} />
          <p>A photo or scan of your signature on white paper. The paper is made see-through.</p>
        </div>
      )}
      <button type="button" className="btn" onClick={() => input.current?.click()}>{value ? 'Pick another picture' : 'Pick a picture'}</button>
      <input ref={input} type="file" accept="image/*" hidden onChange={e => { void take(e.target.files?.[0]); e.target.value = '' }} />
    </div>
  )
}

/** Turn light paper see-through, keep the ink, crop and shrink. */
async function imageToSignature(f: File): Promise<string> {
  const url = URL.createObjectURL(f)
  try {
    const img = await new Promise<HTMLImageElement>((res, rej) => { const i = new Image(); i.onload = () => res(i); i.onerror = () => rej(new Error('That picture could not be opened.')); i.src = url })
    const k = Math.min(1, 1600 / Math.max(img.naturalWidth, img.naturalHeight))
    const c = document.createElement('canvas')
    c.width = Math.max(1, Math.round(img.naturalWidth * k)); c.height = Math.max(1, Math.round(img.naturalHeight * k))
    const ctx = c.getContext('2d')!
    ctx.drawImage(img, 0, 0, c.width, c.height)
    const id = ctx.getImageData(0, 0, c.width, c.height)
    const d = id.data
    // the paper's brightness: the 90th percentile of luminance
    const hist = new Uint32Array(256)
    for (let i = 0; i < d.length; i += 4) hist[Math.round(0.299 * d[i]! + 0.587 * d[i + 1]! + 0.114 * d[i + 2]!)]!++
    let acc = 0, paper = 255
    const total = d.length / 4
    for (let v = 0; v < 256; v++) { acc += hist[v]!; if (acc >= total * 0.9) { paper = v; break } }
    const cut = Math.max(40, paper - 70)
    for (let i = 0; i < d.length; i += 4) {
      const lum = 0.299 * d[i]! + 0.587 * d[i + 1]! + 0.114 * d[i + 2]!
      const a = d[i + 3]! === 0 ? 0 : lum >= paper - 12 ? 0 : lum <= cut ? 255 : Math.round(255 * (paper - 12 - lum) / Math.max(1, paper - 12 - cut))
      d[i + 3] = Math.min(d[i + 3]!, a)
    }
    ctx.putImageData(id, 0, 0)
    const png = trimToPNG(c, 'signature')
    if (!png) throw new Error('No signature found in that picture — try a darker pen or a brighter photo.')
    return png
  } finally { URL.revokeObjectURL(url) }
}
