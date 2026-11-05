// The pages of a PDF one under the other, fitted to the width, each drawn
// only when it comes near the screen. Each page gets an overlay layer of the
// same size for the boxes.
import React, { useEffect, useLayoutEffect, useRef, useState } from 'react'
import type { PDFDocumentProxy } from 'pdfjs-dist'
import { loadPdf, renderPage } from '../../lib/pdf'
import type { PageSize } from '../../lib/types'
import '../../styles/editor.css'

export interface PageGeom { page: number; width: number; height: number }

interface Props {
  url: string
  headers?: Record<string, string>
  /** sizes known before the PDF loads (points, as shown) */
  pages: PageSize[]
  /** widest a page gets, in CSS pixels */
  maxWidth?: number
  /** side padding inside the column */
  gutter?: number
  overlay?: (g: PageGeom) => React.ReactNode
  onPageClick?: (page: number, fx: number, fy: number, e: React.MouseEvent<HTMLDivElement>) => void
  onDropOnPage?: (page: number, fx: number, fy: number, e: React.DragEvent<HTMLDivElement>) => void
  onLoaded?: (doc: PDFDocumentProxy) => void
  onVisiblePage?: (page: number) => void
  className?: string
  pageClassName?: string
}

export default function PdfPages({ url, headers, pages, maxWidth = 920, gutter = 16, overlay, onPageClick, onDropOnPage, onLoaded, onVisiblePage, className = '', pageClassName = '' }: Props) {
  const wrap = useRef<HTMLDivElement>(null)
  const [width, setWidth] = useState(0)
  const [doc, setDoc] = useState<PDFDocumentProxy | null>(null)
  const [sizes, setSizes] = useState<PageSize[]>(pages)
  const [error, setError] = useState('')
  const cb = useRef({ onLoaded, onVisiblePage })
  cb.current = { onLoaded, onVisiblePage }

  useLayoutEffect(() => {
    const el = wrap.current!
    const measure = () => setWidth(el.clientWidth)
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    measure()
    return () => ro.disconnect()
  }, [])

  useEffect(() => { if (pages.length) setSizes(pages) }, [pages])

  useEffect(() => {
    let gone = false
    setError('')
    loadPdf(url, headers).then(async d => {
      if (gone) return
      if (!pages.length || pages.length !== d.numPages) {
        const s: PageSize[] = []
        for (let i = 1; i <= d.numPages; i++) {
          const vp = (await d.getPage(i)).getViewport({ scale: 1 })
          s.push({ w: vp.width, h: vp.height })
        }
        if (!gone) setSizes(s)
      }
      setDoc(d)
      cb.current.onLoaded?.(d)
    }).catch(e => { if (!gone) setError((e as Error)?.message || 'The PDF could not be opened.') })
    return () => { gone = true }
  }, [url, JSON.stringify(headers)]) // eslint-disable-line react-hooks/exhaustive-deps

  // the page most in view
  useEffect(() => {
    const el = wrap.current
    if (!el || !cb.current.onVisiblePage) return
    const ratios = new Map<number, number>()
    const io = new IntersectionObserver(es => {
      for (const e of es) ratios.set(Number((e.target as HTMLElement).dataset.page), e.intersectionRatio)
      let best = 0, page = 0
      ratios.forEach((r, p) => { if (r > best) { best = r; page = p } })
      if (page) cb.current.onVisiblePage?.(page)
    }, { threshold: [0, 0.25, 0.5, 0.75, 1] })
    el.querySelectorAll('[data-page]').forEach(p => io.observe(p))
    return () => io.disconnect()
  }, [sizes.length, width])

  const pageW = Math.max(160, Math.min(maxWidth, width - gutter * 2))
  if (error) return <div ref={wrap} className={`pdf-pages ${className}`}><div className="pdf-error" role="alert">The PDF could not be opened: {error}</div></div>
  return (
    <div ref={wrap} className={`pdf-pages ${className}`}>
      {width > 0 && sizes.map((s, i) => {
        const h = Math.round(pageW * (s.h / s.w))
        return <Page key={i} n={i + 1} doc={doc} width={pageW} height={h} className={pageClassName} overlay={overlay} onPageClick={onPageClick} onDropOnPage={onDropOnPage} />
      })}
    </div>
  )
}

function Page({ n, doc, width, height, className, overlay, onPageClick, onDropOnPage }: {
  n: number; doc: PDFDocumentProxy | null; width: number; height: number; className: string
  overlay?: (g: PageGeom) => React.ReactNode
  onPageClick?: Props['onPageClick']; onDropOnPage?: Props['onDropOnPage']
}) {
  const ref = useRef<HTMLDivElement>(null)
  const canvas = useRef<HTMLCanvasElement>(null)
  const [near, setNear] = useState(false)
  const [drawnAt, setDrawnAt] = useState(0)

  useEffect(() => {
    const el = ref.current!
    const io = new IntersectionObserver(es => setNear(es.some(e => e.isIntersecting)), { rootMargin: '900px 0px' })
    io.observe(el)
    return () => io.disconnect()
  }, [])

  // draw when near; draw again (keeping the old picture meanwhile) when the width changed a lot
  useEffect(() => {
    if (!doc || !near || !canvas.current) return
    if (drawnAt && Math.abs(drawnAt - width) < 24) return
    let cancel = () => {}
    const t = setTimeout(() => {
      if (!canvas.current) return
      const r = renderPage(doc, n, canvas.current, width)
      cancel = r.cancel
      r.done.then(() => setDrawnAt(width)).catch(() => {})
    }, drawnAt ? 180 : 0)
    return () => { clearTimeout(t); cancel() }
  }, [doc, near, width, n, drawnAt])

  const frac = (e: { clientX: number; clientY: number }) => {
    const r = ref.current!.getBoundingClientRect()
    return { fx: (e.clientX - r.left) / r.width, fy: (e.clientY - r.top) / r.height }
  }

  return (
    <div ref={ref} className={`pdf-page ${className}`} data-page={n} style={{ width, height }}
      onClick={onPageClick ? e => { const { fx, fy } = frac(e); onPageClick(n, fx, fy, e) } : undefined}
      onDragOver={onDropOnPage ? e => { if (e.dataTransfer.types.includes('text/x-sign-kind')) { e.preventDefault(); e.dataTransfer.dropEffect = 'copy' } } : undefined}
      onDrop={onDropOnPage ? e => { e.preventDefault(); const { fx, fy } = frac(e); onDropOnPage(n, fx, fy, e) } : undefined}>
      <canvas ref={canvas} className={`pdf-canvas ${drawnAt ? 'drawn' : ''}`} aria-hidden="true" />
      {!drawnAt && <div className="pdf-page-wait" aria-hidden="true" />}
      <div className="pdf-overlay">{overlay?.({ page: n, width, height })}</div>
      <span className="pdf-page-no" aria-hidden="true">{n}</span>
    </div>
  )
}

/** Scroll the nearest scroller so that page n (and optionally a spot on it) is in view. */
export function scrollToSpot(container: HTMLElement | null, page: number, fy = 0, smooth = true) {
  const el = (container || document).querySelector<HTMLElement>(`.pdf-page[data-page="${page}"]`)
  if (!el) return
  const scroller = findScroller(el)
  const top = el.getBoundingClientRect().top - (scroller === document.scrollingElement ? 0 : (scroller as HTMLElement).getBoundingClientRect().top) + (scroller as HTMLElement).scrollTop
  const target = top + el.clientHeight * fy - (scroller as HTMLElement).clientHeight * 0.32
  ;(scroller as HTMLElement).scrollTo({ top: Math.max(0, target), behavior: smooth ? 'smooth' : 'auto' })
}

function findScroller(el: HTMLElement): Element {
  let p: HTMLElement | null = el.parentElement
  while (p) {
    const s = getComputedStyle(p)
    if (/(auto|scroll)/.test(s.overflowY) && p.scrollHeight > p.clientHeight) return p
    p = p.parentElement
  }
  return document.scrollingElement || document.documentElement
}
