// What a filled-in box shows: the signature picture, the text, or a tick.
import type { FieldKind } from '../../lib/types'

export default function FieldValue({ kind, value, heightPx, widthPx }: { kind: FieldKind; value: string; heightPx: number; widthPx?: number }) {
  if (!value) return null
  if (kind === 'signature' || kind === 'initials') {
    return value.startsWith('data:image/') ? <img className="fv-img" src={value} alt={kind === 'initials' ? 'Initials' : 'Signature'} draggable={false} /> : null
  }
  if (kind === 'checkbox') {
    return value === '1' || value === 'true'
      ? <svg className="fv-tick" viewBox="0 0 24 24" aria-label="Ticked"><path d="M4.5 12.5l5 5L19.5 6.5" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round" /></svg>
      : null
  }
  return <span className="fv-text" style={{ fontSize: textSize(heightPx, widthPx, value) }}>{value}</span>
}

/** A font size that fits one line in a box this tall (and, given the text, this wide). */
export function textSize(heightPx: number, widthPx?: number, text?: string): number {
  let size = Math.min(22, heightPx * 0.62)
  if (widthPx && text) size = Math.min(size, (widthPx - 6) / (Math.max(1, text.length) * 0.55))
  return Math.max(6, size)
}
