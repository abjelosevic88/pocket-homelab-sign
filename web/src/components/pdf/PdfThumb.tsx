// A small picture of one page of a PDF, drawn when it scrolls into view.
import { useEffect, useRef, useState } from 'react'
import { loadPdf, renderPage } from '../../lib/pdf'
import '../../styles/editor.css'

export default function PdfThumb({ url, width, page = 1, headers }: { url: string; width: number; page?: number; headers?: Record<string, string> }) {
  const box = useRef<HTMLDivElement>(null)
  const canvas = useRef<HTMLCanvasElement>(null)
  const [ratio, setRatio] = useState(1.414)
  const [state, setState] = useState<'idle' | 'ok' | 'err'>('idle')
  const [seen, setSeen] = useState(false)

  useEffect(() => {
    const el = box.current
    if (!el) return
    const io = new IntersectionObserver(es => { if (es.some(e => e.isIntersecting)) { setSeen(true); io.disconnect() } }, { rootMargin: '300px' })
    io.observe(el)
    return () => io.disconnect()
  }, [])

  useEffect(() => {
    if (!seen || !url) return
    let cancel = () => {}
    let gone = false
    loadPdf(url, headers).then(async doc => {
      if (gone) return
      const n = Math.min(Math.max(1, page), doc.numPages)
      const p = await doc.getPage(n)
      const vp = p.getViewport({ scale: 1 })
      if (gone) return
      setRatio(vp.height / vp.width)
      const r = renderPage(doc, n, canvas.current!, width)
      cancel = r.cancel
      await r.done
      if (!gone) setState('ok')
    }).catch(() => { if (!gone) setState('err') })
    return () => { gone = true; cancel() }
  }, [seen, url, page, width, JSON.stringify(headers)]) // eslint-disable-line react-hooks/exhaustive-deps

  return (
    <div ref={box} className={`pdf-thumb ${state}`} style={{ width, height: Math.round(width * ratio) }}>
      <canvas ref={canvas} aria-hidden="true" />
      {state === 'err' && <span className="pdf-thumb-err">PDF</span>}
    </div>
  )
}
