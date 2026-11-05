// Boxes on a page: the kinds, their colours per person, default sizes and the
// "find where to sign" heuristic over the PDF's words.
import type { FieldKind, PageSize } from './types'

export interface FieldKindInfo {
  kind: FieldKind
  label: string
  /** shown inside an empty box */
  hint: string
  /** glyph name for components/pdf/glyphs */
  icon: string
  /** default size as fractions of an A4 portrait page */
  w: number
  h: number
}

export const FIELD_KINDS: FieldKindInfo[] = [
  { kind: 'signature', label: 'Signature', hint: 'Sign here', icon: 'signature', w: 0.3, h: 0.06 },
  { kind: 'initials', label: 'Initials', hint: 'Initials', icon: 'initials', w: 0.1, h: 0.045 },
  { kind: 'name', label: 'Name', hint: 'Full name', icon: 'user', w: 0.28, h: 0.03 },
  { kind: 'date', label: 'Date', hint: 'Date', icon: 'calendar', w: 0.16, h: 0.03 },
  { kind: 'text', label: 'Text', hint: 'Text', icon: 'text', w: 0.28, h: 0.03 },
  { kind: 'checkbox', label: 'Checkbox', hint: '', icon: 'checkbox', w: 0.03, h: 0.021 },
  { kind: 'email', label: 'Email', hint: 'Email', icon: 'mail', w: 0.28, h: 0.03 },
  { kind: 'company', label: 'Company', hint: 'Company', icon: 'building', w: 0.28, h: 0.03 },
  { kind: 'title', label: 'Job title', hint: 'Job title', icon: 'badge', w: 0.22, h: 0.03 },
]

export const FIELD_LABELS: Record<FieldKind, string> = Object.fromEntries(FIELD_KINDS.map(k => [k.kind, k.label])) as Record<FieldKind, string>

export function kindInfo(kind: FieldKind): FieldKindInfo {
  return FIELD_KINDS.find(k => k.kind === kind) || FIELD_KINDS[0]!
}

/** Six colours that stay apart from each other and read on white and on the
 *  dark theme (mid-tone, used for borders, tints and dots). */
const COLORS = ['#3f5bd8', '#d9480f', '#0b8a6b', '#b8338a', '#8a6a00', '#6741d9']
export function recipientColor(i: number): string {
  return COLORS[((i % COLORS.length) + COLORS.length) % COLORS.length]!
}

/** A box's size on a page of this shape: the defaults are for A4 portrait,
 *  so a landscape page keeps the same size in points. */
export function defaultSize(kind: FieldKind, page?: PageSize): { w: number; h: number } {
  const k = kindInfo(kind)
  if (!page || !page.w || !page.h) return { w: k.w, h: k.h }
  const A4W = 595.28, A4H = 841.89
  return { w: Math.min(0.9, (k.w * A4W) / page.w), h: Math.min(0.5, (k.h * A4H) / page.h) }
}

export const clamp = (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, v))

/** Keep a box inside its page. */
export function fitInPage<T extends { x: number; y: number; w: number; h: number }>(b: T): T {
  const w = clamp(b.w, 0.01, 1)
  const h = clamp(b.h, 0.008, 1)
  return { ...b, w, h, x: clamp(b.x, 0, 1 - w), y: clamp(b.y, 0, 1 - h) }
}

/** A run of text on a page, coordinates as fractions (origin top-left). */
export interface TextRun { page: number; text: string; x: number; y: number; w: number; h: number }

export interface Suggestion { kind: FieldKind; page: number; x: number; y: number; w: number; h: number; label: string; recipient_index: number }

const SIGN_WORDS = /\b(signature|sign here|potpis|potpisnik|unterschrift|firma|podpis|signed by)\b/i
const DATE_WORDS = /\b(date|datum|dated|mjesto i datum|place and date)\b/i
const NAME_WORDS = /\b(name|ime i prezime|ime|full name|printed name|print name|naziv)\b/i
const INITIAL_WORDS = /\b(initials|inicijali|paraf)\b/i
const LINE = /_{5,}|\.{8,}|…{3,}/

/** Where a document probably wants boxes: words like "Signature:", "Potpis",
 *  "Date" with a line of underscores next to or under them, and bare lines
 *  close to such words. People are spread over the signature blocks found
 *  from top to bottom, left to right (block N → person N). */
export function detectFields(runs: TextRun[], pages: PageSize[], people: number): Suggestion[] {
  const out: Suggestion[] = []
  const byPage = new Map<number, TextRun[]>()
  for (const r of runs) {
    if (!byPage.has(r.page)) byPage.set(r.page, [])
    byPage.get(r.page)!.push(r)
  }
  let block = 0
  const pagesSorted = [...byPage.keys()].sort((a, b) => a - b)
  for (const page of pagesSorted) {
    const list = byPage.get(page)!.slice().sort((a, b) => (a.y - b.y) || (a.x - b.x))
    const size = pages[page - 1]
    const used: { x: number; y: number; w: number; h: number }[] = []
    const overlaps = (b: { x: number; y: number; w: number; h: number }) =>
      used.some(u => b.x < u.x + u.w && b.x + b.w > u.x && b.y < u.y + u.h && b.y + b.h > u.y)
    for (const r of list) {
      const t = r.text.trim()
      if (!t) continue
      let kind: FieldKind | null = null
      const short = t.length <= 32
      if (INITIAL_WORDS.test(t) && short) kind = 'initials'
      else if (SIGN_WORDS.test(t) && (short || LINE.test(t))) kind = 'signature'
      else if (DATE_WORDS.test(t) && (short || LINE.test(t))) kind = 'date'
      else if (NAME_WORDS.test(t) && (short || LINE.test(t))) kind = 'name'
      if (!kind) continue
      const def = defaultSize(kind, size)
      // the next words on the same row limit how wide a box can be
      const rowNext = (x: number) => list.filter(o => o !== r && Math.abs(o.y - r.y) < r.h * 0.9 && o.x > x + 0.005).sort((a, b) => a.x - b.x)[0]
      const room = (x: number) => { const n = rowNext(x); return n ? Math.max(0.05, n.x - x - 0.012) : 0.98 - x }
      // a line on the same row to the right, or right below
      const sameRow = list.find(o => o !== r && LINE.test(o.text) && Math.abs(o.y - r.y) < r.h * 1.2 && o.x >= r.x)
      const below = list.find(o => o !== r && LINE.test(o.text) && o.y > r.y && o.y - r.y < 0.06 && Math.abs(o.x - r.x) < 0.25)
      let box: { x: number; y: number; w: number; h: number }
      const inline = LINE.test(t)
      if (inline) {
        // "Potpis: ________" in one run: put the box over the line part
        const at = t.search(LINE)
        const frac = at > 0 ? at / t.length : 0.3
        const x = r.x + r.w * frac
        box = { x, y: r.y + r.h - def.h, w: Math.max(def.w * 0.6, r.x + r.w - x), h: def.h }
      } else if (sameRow) {
        box = { x: sameRow.x, y: sameRow.y + sameRow.h - def.h, w: Math.max(def.w * 0.6, sameRow.w), h: def.h }
      } else if (below) {
        box = { x: below.x, y: below.y + below.h - def.h, w: Math.max(def.w * 0.6, below.w), h: def.h }
      } else if (/[:：]\s*$/.test(t)) {
        // "Signature:" — the box goes to the right of it
        const x = r.x + r.w + 0.01
        box = { x, y: r.y + r.h - def.h, w: Math.min(def.w, room(x)), h: def.h }
        if (box.w < def.w * 0.5) box = { x: r.x, y: r.y + r.h + 0.006, w: Math.min(def.w, room(r.x)), h: def.h }
      } else if (short && r.y - def.h > 0.01) {
        // a bare "Signature" / "Name" / "Date" under a drawn line: the box sits on the line, above the word
        box = { x: r.x, y: r.y - def.h - 0.003, w: Math.min(def.w, room(r.x)), h: def.h }
      } else continue
      box = fitInPage({ ...box, w: Math.min(box.w, kind === 'signature' ? 0.42 : 0.4) })
      if (overlaps(box)) continue
      used.push(box)
      if (kind === 'signature') block++
      out.push({ kind, page, ...box, label: '', recipient_index: Math.max(0, Math.min(people - 1, Math.max(0, block - 1))) })
    }
  }
  // a date or name belongs to the signature block nearest above it
  for (const s of out) {
    if (s.kind === 'signature') continue
    const sig = out.filter(o => o.kind === 'signature' && o.page === s.page && Math.abs(o.y - s.y) < 0.12)
      .sort((a, b) => Math.abs(a.y - s.y) + Math.abs(a.x - s.x) - (Math.abs(b.y - s.y) + Math.abs(b.x - s.x)))[0]
    if (sig) s.recipient_index = sig.recipient_index
  }
  return out
}

/** Today in a plain format: DD.MM.YYYY for documents in Bosnian/Croatian/
 *  Serbian (and German), else "5 Nov 2026". */
export function todayFor(text: string, d = new Date()): string {
  return todayAs(looksLocal(text), d)
}

export function todayAs(local: boolean, d = new Date()): string {
  if (local) return `${String(d.getDate()).padStart(2, '0')}.${String(d.getMonth() + 1).padStart(2, '0')}.${d.getFullYear()}.`
  return d.toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric' })
}

export function looksLocal(text: string): boolean {
  return /[čćđšž]|\b(ugovor|potpis|datum|izjava|saglasnost|zakup|stana|und|vertrag|unterschrift)\b/i.test(text)
}
