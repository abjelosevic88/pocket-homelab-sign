/// <reference types="vite/client" />
// pdf.js: open a PDF once per address, draw a page sharp on any screen, and
// read its words with where they are (for search, AI and "find where to sign").
import type { PDFDocumentProxy, PDFPageProxy } from 'pdfjs-dist'
import workerUrl from 'pdfjs-dist/legacy/build/pdf.worker.min.mjs?url'
import type { TextRun } from './fields'

// pdf.js is big: loaded the first time a PDF is shown, not with the app.
type PdfJs = typeof import('pdfjs-dist/legacy/build/pdf.mjs')
let lib: Promise<PdfJs> | null = null
function pdfjsLib(): Promise<PdfJs> {
  if (!lib) {
    lib = import('pdfjs-dist/legacy/build/pdf.mjs').then(m => { m.GlobalWorkerOptions.workerSrc = workerUrl; return m })
    lib.catch(() => { lib = null })
  }
  return lib
}

export type PdfDoc = PDFDocumentProxy

const docs = new Map<string, { promise: Promise<PDFDocumentProxy>; destroy: () => void }>()

function keyOf(url: string, headers?: Record<string, string>) {
  return url + (headers ? ' ' + JSON.stringify(headers) : '')
}

/** Open a PDF (shared between every viewer of the same address). */
export function loadPdf(url: string, headers?: Record<string, string>): Promise<PDFDocumentProxy> {
  const key = keyOf(url, headers)
  let d = docs.get(key)
  if (!d) {
    let destroy = () => {}
    const promise = pdfjsLib().then(pdfjs => {
      const task = pdfjs.getDocument({ url, httpHeaders: headers, withCredentials: true, enableXfa: false })
      destroy = () => { void task.destroy() }
      return task.promise
    })
    d = { promise, destroy: () => destroy() }
    d.promise.catch(() => docs.delete(key))
    docs.set(key, d)
  }
  return d.promise
}

/** Forget a PDF (its address now serves another file). */
export function dropPdf(url: string) {
  for (const k of [...docs.keys()]) if (k === url || k.startsWith(url + ' ')) {
    docs.get(k)?.destroy()
    docs.delete(k)
  }
}

export interface Rendering { cancel: () => void; done: Promise<void> }

/** Draw page `n` (1-based) into canvas, `cssWidth` pixels wide on screen. */
export function renderPage(doc: PDFDocumentProxy, n: number, canvas: HTMLCanvasElement, cssWidth: number): Rendering {
  let task: { cancel: () => void; promise: Promise<void> } | null = null
  let cancelled = false
  const done = (async () => {
    const page: PDFPageProxy = await doc.getPage(n)
    if (cancelled) return
    const base = page.getViewport({ scale: 1 })
    const dpr = Math.min(window.devicePixelRatio || 1, 3)
    const scale = (cssWidth / base.width) * dpr
    const vp = page.getViewport({ scale })
    // keep the canvas under ~16 MP (iOS refuses bigger ones)
    const limit = 16_000_000
    let w = Math.floor(vp.width), h = Math.floor(vp.height)
    let viewport = vp
    if (w * h > limit) {
      const k = Math.sqrt(limit / (w * h))
      viewport = page.getViewport({ scale: scale * k })
      w = Math.floor(viewport.width); h = Math.floor(viewport.height)
    }
    canvas.width = w
    canvas.height = h
    const t = page.render({ canvas, viewport })
    task = { cancel: () => t.cancel(), promise: t.promise }
    try {
      await t.promise
    } catch (e) {
      if ((e as Error)?.name !== 'RenderingCancelledException') throw e
    }
  })()
  return { cancel: () => { cancelled = true; task?.cancel() }, done }
}

/** Every text run on every page, as fractions of the page as shown. */
export async function textRuns(doc: PDFDocumentProxy, maxPages = 60): Promise<TextRun[]> {
  const pdfjs = await pdfjsLib()
  const out: TextRun[] = []
  const n = Math.min(doc.numPages, maxPages)
  for (let p = 1; p <= n; p++) {
    const page = await doc.getPage(p)
    const vp = page.getViewport({ scale: 1 })
    const content = await page.getTextContent()
    for (const it of content.items) {
      if (!('str' in it) || !it.str.trim()) continue
      const tx = pdfjs.Util.transform(vp.transform, it.transform) as number[]
      const fontH = Math.hypot(tx[2]!, tx[3]!) || 10
      const width = (it.width || 0) * (vp.scale || 1)
      const x = tx[4]!, yBase = tx[5]!
      out.push({
        page: p,
        text: it.str,
        x: clamp01(x / vp.width),
        y: clamp01((yBase - fontH) / vp.height),
        w: clamp01(width / vp.width),
        h: clamp01((fontH * 1.15) / vp.height),
      })
    }
    page.cleanup()
  }
  return out
}

/** The document's words, page after page (for search and AI). */
export async function fullText(doc: PDFDocumentProxy, maxChars = 200_000): Promise<string> {
  let s = ''
  for (let p = 1; p <= doc.numPages && s.length < maxChars; p++) {
    const page = await doc.getPage(p)
    const content = await page.getTextContent()
    let line = ''
    let lastY: number | null = null
    for (const it of content.items) {
      if (!('str' in it)) continue
      const y = it.transform[5] as number
      if (lastY !== null && Math.abs(y - lastY) > 2) { s += line.trimEnd() + '\n'; line = '' }
      line += it.str + (it.hasEOL ? '\n' : '')
      lastY = y
    }
    s += line.trimEnd() + '\n\n'
    page.cleanup()
  }
  return s.slice(0, maxChars).trim()
}

const clamp01 = (v: number) => Math.min(1, Math.max(0, v))
