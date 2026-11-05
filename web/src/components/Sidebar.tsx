// Left column: the new-document button, sections with counts, what waits for others — the Pocket Calendar sidebar.
import { Link, NavLink, useLocation } from 'react-router-dom'
import { useApp } from '../lib/app-context'
import { useData } from '../lib/data'
import { Icon } from './icons'

export function Sidebar({ onAdd, onNavigate }: { onAdd: () => void; onNavigate: () => void }) {
  const { status, settings } = useApp()
  const { overview: o } = useData()
  const loc = useLocation()
  const title = settings?.title || status?.title || 'Pocket Sign'
  const q = new URLSearchParams(loc.search)
  const onDocs = loc.pathname === '/documents'
  const toSignActive = onDocs && q.get('status') === 'to_sign'
  const nav: { to: string; label: string; icon: string; end?: boolean; count?: number; warn?: boolean; active?: boolean }[] = [
    { to: '/', label: 'Overview', icon: 'home', end: true },
    { to: '/documents?status=to_sign', label: 'To sign', icon: 'inbox', count: o?.counts.to_sign, warn: true, active: toSignActive },
    { to: '/documents', label: 'Documents', icon: 'file-text', count: o?.counts.pending, active: onDocs && !toSignActive },
    { to: '/templates', label: 'Templates', icon: 'template', count: o?.counts.templates },
    { to: '/check', label: 'Check a PDF', icon: 'check-shield' },
  ]
  const waiting = o?.waiting || []
  return (
    <aside className="sidebar" aria-label="Pocket Sign">
      <div className="sb-brand">
        <img src="/favicon.svg" alt="" className="sb-logo" />
        <span className="sb-title">{title !== 'Pocket Sign' ? title : <>Pocket <b>Sign</b></>}</span>
        {status?.version && <span className="sb-version" title={`Version ${status.version}`}>{/^v?\d+\.\d+/.test(status.version) ? 'v' + status.version.replace(/^v/, '').replace(/[-+].*$/, '') : status.version}</span>}
      </div>
      <button type="button" className="btn primary create-btn" onClick={onAdd} title="New document (N)">
        <Icon name="plus" size={15} strokeWidth={2.2} />New document
      </button>

      <nav className="sb-nav" aria-label="Sections">
        {nav.map(n => (
          <NavLink key={n.to} to={n.to} end={n.end} onClick={onNavigate}
            className={({ isActive }) => `sb-nav-item ${(n.active ?? isActive) ? 'active' : ''}`}>
            <Icon name={n.icon} size={16} />{n.label}
            {!!n.count && <span className={`sb-count ${n.warn ? 'warn' : ''}`}>{n.count}</span>}
          </NavLink>
        ))}
      </nav>

      <section className="sb-sec">
        <h4 className="sb-h"><Link to="/documents?status=pending" className="sb-h-btn" onClick={onNavigate}>Waiting for others</Link></h4>
        {o && waiting.length === 0 && <div className="sb-row sb-empty muted"><Icon name="check" size={14} />Nothing waiting</div>}
        {waiting.slice(0, 10).map(d => (
          <NavLink key={d.id} to={`/documents/${d.id}`} onClick={onNavigate} className={({ isActive }) => `sb-row sb-doc ${isActive ? 'active' : ''}`}
            title={`${d.title} — ${d.progress.done} of ${d.progress.total} done${d.next ? `, waiting for ${d.next}` : ''}`}>
            <span className="sb-prog" aria-hidden="true"><span style={{ width: `${d.progress.total ? Math.round(100 * d.progress.done / d.progress.total) : 0}%` }} /></span>
            <span className="grow ellipsis">{d.title}</span>
            <span className="sb-frac">{d.progress.done}/{d.progress.total}</span>
          </NavLink>
        ))}
        {waiting.length > 10 && <Link to="/documents?status=pending" className="sb-row sb-more" onClick={onNavigate}>{waiting.length - 10} more…</Link>}
      </section>

      <div className="sb-foot">
        <Link to="/settings" className="sb-foot-link" onClick={onNavigate}><Icon name="settings" size={15} />Settings</Link>
        <button type="button" className="sb-foot-link" onClick={() => { onNavigate(); window.dispatchEvent(new CustomEvent('psg:shortcuts')) }}><Icon name="keyboard" size={15} />Shortcuts</button>
      </div>
    </aside>
  )
}
