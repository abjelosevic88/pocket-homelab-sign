import { AskButton } from '../components/AskButton'
import React, { useEffect, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { api, V1 } from '../lib/api'
import { useApp } from '../lib/app-context'
import { announceChange } from '../lib/data'
import type { APIToken, AppSlug, ConnMode, Settings as SettingsT, User } from '../lib/account'
import type { SavedSignature } from '../lib/types'
import { DATE_FORMATS, TIME_FORMATS, fmtBytes, fmtDate, fmtDateTime, type DateFormat, type TimeFormat } from '../lib/format'
import { Avatar, Confirm, CoreHint, Field, Loading, Modal, Segmented, SettingRow, Switch, Tabs, errMsg, useAsync, useIsMobile, useToast } from '../components/ui'
import { Icon } from '../components/icons'
import { Select } from '../components/Select'
import { ShortcutsSheet } from '../components/ShortcutsSheet'
import { PocketModelSelect } from '../components/PocketModelSelect'
import SignatureDialog from '../components/SignatureDialog'

type TabId = 'general' | 'signature' | 'email' | 'notifications' | 'apps' | 'ai' | 'profile' | 'people' | 'tokens' | 'data' | 'about'

const TABS: { id: TabId; label: string; icon: string; sub: string }[] = [
  { id: 'general', label: 'General', icon: 'sliders', sub: 'How new documents start: how long links last, reminders, the order people sign in, and your dates.' },
  { id: 'signature', label: 'My signature', icon: 'signature', sub: 'Your saved signature and initials, ready to place with one tap.' },
  { id: 'email', label: 'Email', icon: 'mail', sub: 'How invitations, reminders and the signed PDF reach people: from your Pocket Mail, your own email server, or not at all.' },
  { id: 'notifications', label: 'Notifications', icon: 'bell', sub: 'A push when someone signs or declines, and when everyone is done.' },
  { id: 'apps', label: 'Connected apps', icon: 'layers', sub: 'Pocket Contacts, Mail, Documents, Files, Tasks and Invoicing.' },
  { id: 'ai', label: 'AI', icon: 'sparkles', sub: 'Summaries in plain words, explanations before you sign, boxes placed for you: Pocket AI through Core, or your own OpenAI key.' },
  { id: 'profile', label: 'Profile', icon: 'user', sub: 'Your name, email and password.' },
  { id: 'people', label: 'People', icon: 'users', sub: 'Everyone who has an account on this box.' },
  { id: 'tokens', label: 'API & shortcuts', icon: 'key', sub: 'Personal tokens for Homepage widgets, Siri Shortcuts and scripts.' },
  { id: 'data', label: 'Backup & data', icon: 'database', sub: 'Download the database, export or import your documents.' },
  { id: 'about', label: 'About', icon: 'info', sub: 'Version, the digital seal and the server.' },
]

export default function Settings() {
  const { tab: raw } = useParams()
  const navigate = useNavigate()
  const mobile = useIsMobile()
  const tab: TabId = TABS.find(t => t.id === raw)?.id || 'general'
  const current = TABS.find(t => t.id === tab)!
  const go = (id: TabId) => navigate(`/settings/${id}`, { replace: true })
  useEffect(() => { document.querySelector('.set-content')?.scrollTo({ top: 0 }) }, [tab])
  useEffect(() => {
    const h = (e: KeyboardEvent) => { if (e.key === 'Escape' && !document.querySelector('.modal-backdrop, .menu, .sel-pop')) navigate('/') }
    window.addEventListener('keydown', h)
    return () => window.removeEventListener('keydown', h)
  }, [navigate])
  return (
    <div className="set-page">
      <header className="set-header">
        <button type="button" className="btn ghost icon-only" aria-label="Back" title="Back (esc)" onClick={() => navigate('/')}><Icon name="chevron-left" size={18} /></button>
        <img src="/favicon.svg" alt="" width={24} height={24} className="set-logo" />
        <h1>Settings</h1>
        <span className="spacer" />
        <AskButton />
      </header>
      {mobile && <div className="set-tabs-mobile"><Tabs tabs={TABS.map(t => ({ id: t.id, label: t.label, icon: t.icon }))} value={tab} onChange={go} /></div>}
      <div className="set-body">
        {!mobile && (
          <nav className="set-nav" aria-label="Settings sections">
            {TABS.map(t => (
              <button key={t.id} type="button" className={`set-nav-item ${t.id === tab ? 'active' : ''}`} aria-current={t.id === tab ? 'page' : undefined} onClick={() => go(t.id)}>
                <Icon name={t.icon} size={16} />{t.label}
              </button>
            ))}
          </nav>
        )}
        <main className="set-content">
          <div className="set-inner" key={tab}>
            <div className="set-title"><h2>{current.label}</h2><p>{current.sub}</p></div>
            {tab === 'general' && <General />}
            {tab === 'signature' && <MySignature />}
            {tab === 'email' && <EmailTab />}
            {tab === 'notifications' && <Notifications />}
            {tab === 'apps' && <Integrations />}
            {tab === 'ai' && <AITab />}
            {tab === 'profile' && <Profile />}
            {tab === 'people' && <Users />}
            {tab === 'tokens' && <Tokens />}
            {tab === 'data' && <Data />}
            {tab === 'about' && <About />}
          </div>
        </main>
      </div>
    </div>
  )
}

function Section({ title, sub, icon, actions, children }: { title: React.ReactNode; sub?: React.ReactNode; icon?: string; actions?: React.ReactNode; children?: React.ReactNode }) {
  return (
    <section className="set-section">
      <div className="set-section-head">
        {icon && <span className="set-app-ico"><Icon name={icon} size={17} /></span>}
        <div className="grow"><h3>{title}</h3>{sub && <p>{sub}</p>}</div>
        {actions && <div className="row">{actions}</div>}
      </div>
      {children && <div className="set-section-body">{children}</div>}
    </section>
  )
}

function useSettingsForm() {
  const { settings, setSettings, user } = useApp()
  const { toast } = useToast()
  const [f, setF] = useState<SettingsT | null>(settings)
  const [busy, setBusy] = useState(false)
  useEffect(() => { if (!f && settings) setF(settings) }, [settings]) // eslint-disable-line react-hooks/exhaustive-deps
  const save = async (patch?: Partial<SettingsT>) => {
    if (!f) return
    setBusy(true)
    try { const s = await api.put<SettingsT>(`${V1}/settings`, { ...f, ...patch }); setSettings(s); setF(s); toast('Saved'); announceChange() } catch (e) { toast((e as Error).message, 'err') } finally { setBusy(false) }
  }
  return { f, setF, save, busy, isAdmin: user?.role === 'admin' }
}

function useTester() {
  const [test, setTest] = useState<Record<string, string>>({})
  const run = async (which: string, url: string, key: string, extra: Record<string, string> = {}) => {
    setTest(t => ({ ...t, [which]: 'testing…' }))
    try { const r = await api.post<{ ok: boolean; message?: string; error?: string }>(`${V1}/integrations/test`, { which, url, key, ...extra }); setTest(t => ({ ...t, [which]: r.ok ? `✓ ${r.message || 'works'}` : `✕ ${r.error}` })) } catch (e) { setTest(t => ({ ...t, [which]: `✕ ${(e as Error).message}` })) }
  }
  const status = (which: string) => <span className={`small ${test[which]?.startsWith('✓') ? 'ok' : test[which]?.startsWith('✕') ? 'bad' : 'muted'}`}>{test[which]}</span>
  return { run, status }
}

const EXPIRY = [0, 7, 14, 30, 60, 90].map(n => ({ value: String(n), label: n ? `${n} days` : 'Never' }))
const REMIND = [0, 1, 2, 3, 5, 7].map(n => ({ value: String(n), label: n ? `Every ${n === 1 ? 'day' : `${n} days`}` : 'No reminders' }))
const withValue = (list: { value: string; label: string }[], v: number, fmt: (n: number) => string) => list.some(o => o.value === String(v)) ? list : [...list, { value: String(v), label: fmt(v) }]

function General() {
  const { f, setF, save, busy, isAdmin } = useSettingsForm()
  const { user } = useApp()
  if (!f) return <Loading />
  return (
    <div className="stack loose">
      <Section title="New documents" icon="file-plus" sub="Every document starts like this; you can change each one before sending.">
        <SettingRow title="Signing links last" help="After that the document expires and nobody can sign it any more.">
          <Select ariaLabel="Links last" value={String(f.default_expiry_days)} onChange={v => setF({ ...f, default_expiry_days: Number(v) })} options={withValue(EXPIRY, f.default_expiry_days, n => `${n} days`)} />
        </SettingRow>
        <SettingRow title="Reminder emails" help="To whoever still has to sign; at most three.">
          <Select ariaLabel="Reminders" value={String(f.default_remind_every)} onChange={v => setF({ ...f, default_remind_every: Number(v) })} options={withValue(REMIND, f.default_remind_every, n => `Every ${n} days`)} />
        </SettingRow>
        <SettingRow title="When there are several people" help="One after another: the next person gets the link when the one before has signed.">
          <Segmented size="sm" value={f.default_order} onChange={v => setF({ ...f, default_order: v })} options={[{ value: 'parallel', label: 'All at once' }, { value: 'sequential', label: 'One after another' }]} />
        </SettingRow>
        <SettingRow title="Add the certificate" help="Pages at the end of the signed PDF with who signed, when, from where, and everything that happened.">
          <Switch checked={f.default_certificate} onChange={v => setF({ ...f, default_certificate: v })} label="Certificate" />
        </SettingRow>
        <SettingRow title="Send me the signed PDF too" help="When everyone is done, the signed PDF goes to you by email as well.">
          <Switch checked={f.copy_me} onChange={v => setF({ ...f, copy_me: v })} label="Copy to me" />
        </SettingRow>
        <SettingRow title="Your name in emails" help={`Empty = your account name${user?.name ? ` (${user.name})` : ''}.`}>
          <input value={f.sender_name} onChange={e => setF({ ...f, sender_name: e.target.value })} placeholder={user?.name || 'Your name'} />
        </SettingRow>
      </Section>
      <Section title="Dates" icon="calendar">
        <SettingRow title="Week starts on"><Segmented size="sm" value={f.week_start} onChange={v => setF({ ...f, week_start: v })} options={[{ value: 1, label: 'Monday' }, { value: 6, label: 'Saturday' }, { value: 7, label: 'Sunday' }]} /></SettingRow>
        <SettingRow title="Date format"><Select ariaLabel="Date format" value={f.date_format} onChange={v => setF({ ...f, date_format: v as DateFormat })} options={DATE_FORMATS.map(d => ({ value: d.id, label: d.label }))} /></SettingRow>
        <SettingRow title="Time format"><Select ariaLabel="Time format" value={f.time_format} onChange={v => setF({ ...f, time_format: v as TimeFormat })} options={TIME_FORMATS.map(d => ({ value: d.id, label: d.label }))} /></SettingRow>
        {isAdmin && <SettingRow title="App title" help="Shown in the sidebar and on the signing pages for everyone on this box."><input value={f.title} onChange={e => setF({ ...f, title: e.target.value })} /></SettingRow>}
      </Section>
      <div className="row"><button type="button" className="btn primary" onClick={() => save()} disabled={busy}>Save changes</button></div>
    </div>
  )
}

function MySignature() {
  const { toast } = useToast()
  const { user } = useApp()
  const { data, reload, error } = useAsync(() => api.get<SavedSignature[]>(`${V1}/signatures`), [])
  const [adding, setAdding] = useState<'' | 'signature' | 'initials'>('')
  const [del, setDel] = useState<SavedSignature | null>(null)
  const act = async (fn: () => Promise<unknown>, msg: string) => { try { await fn(); reload(); toast(msg) } catch (e) { toast(errMsg(e), 'err') } }
  if (error) return <div className="callout danger"><Icon name="alert" size={15} /><span>{error}</span></div>
  if (!data) return <Loading />
  const kinds: { kind: 'signature' | 'initials'; title: string; sub: string }[] = [
    { kind: 'signature', title: 'Signature', sub: 'Placed on signature boxes, in documents you sign here and ones others send you.' },
    { kind: 'initials', title: 'Initials', sub: 'For initials boxes (“initial every page”).' },
  ]
  return (
    <div className="stack loose">
      {kinds.map(k => {
        const list = data.filter(s => s.kind === k.kind)
        const def = list.find(s => s.is_default) || list[0]
        return (
          <Section key={k.kind} title={k.title} icon={k.kind === 'signature' ? 'signature' : 'pen'} sub={k.sub}
            actions={<button type="button" className="btn sm primary" onClick={() => setAdding(k.kind)}><Icon name="plus" size={14} />{list.length ? 'Add another' : `Make your ${k.kind}`}</button>}>
            {list.length === 0 ? <p className="muted" style={{ margin: 0 }}>None saved yet. You can also save one the first time you sign.</p> : (
              <div className="sig-grid">
                {list.map(s => (
                  <div key={s.id} className={`sig-tile ${s === def ? 'is-default' : ''}`}>
                    <img src={s.data} alt={`${k.title} ${s.method === 'type' ? `typed: ${s.typed_text}` : s.method === 'upload' ? 'uploaded' : 'drawn'}`} />
                    <div className="sig-foot">
                      <span className="muted small">{s === def ? <b className="ok-text">Used by default</b> : s.method === 'type' ? 'Typed' : s.method === 'upload' ? 'Uploaded' : 'Drawn'} · {fmtDate(s.created_at)}</span>
                      <span className="row">
                        {s !== def && <button type="button" className="btn ghost sm" onClick={() => act(() => api.post(`${V1}/signatures/${s.id}/default`, {}), 'Used by default now')}>Use this</button>}
                        <button type="button" className="btn ghost icon-only sm danger-text" aria-label="Delete" title="Delete" onClick={() => setDel(s)}><Icon name="trash" size={14} /></button>
                      </span>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </Section>
        )
      })}
      <p className="muted small">Your signature is only placed where you sign yourself; nobody else can use it.</p>
      {adding && <SignatureDialog kind={adding} name={user?.name || ''} allowSave={false} onClose={() => setAdding('')}
        onDone={r => { const kind = adding; setAdding(''); act(() => api.post(`${V1}/signatures`, { kind, method: r.method, data: r.data, typed_text: r.typed_text, font: r.font, is_default: !data.some(s => s.kind === kind) }), 'Saved') }} />}
      {del && <Confirm title="Delete it?" confirmLabel="Delete" message="Documents you already signed keep it; it is only gone from here." onCancel={() => setDel(null)}
        onConfirm={() => { const s = del; setDel(null); act(() => api.del(`${V1}/signatures/${s.id}`), 'Deleted') }} />}
    </div>
  )
}

function EmailTab() {
  const { f, setF, save, busy } = useSettingsForm()
  const { run, status } = useTester()
  const { toast } = useToast()
  const [testing, setTesting] = useState(false)
  if (!f) return <Loading />
  const coreOn = f.core_configured && f.core_registered !== false
  const mailPossible = coreOn || f.mail_mode === 'direct'
  const via = f.email_via === 'mail' && !mailPossible ? 'none' : f.email_via
  const testMail = async () => {
    setTesting(true)
    try { const r = await api.post<{ ok: boolean; error?: string }>(`${V1}/email/test`, {}); toast(r.ok ? 'Test email sent to you' : r.error || 'It did not go out', r.ok ? 'ok' : 'err') } catch (e) { toast(errMsg(e), 'err') } finally { setTesting(false) }
  }
  return (
    <div className="stack loose">
      <Section title="How emails go out" icon="send" sub="The invitation with each person’s link, reminders, the code some people need, and the signed PDF at the end.">
        <SettingRow title="Send them" stack>
          <Segmented value={via} onChange={v => setF({ ...f, email_via: v })} options={[
            { value: 'mail', label: 'From my Pocket Mail', disabled: !mailPossible, title: mailPossible ? 'From one of your own mail accounts; it lands in your Sent folder' : 'Needs Pocket Core (or a direct Pocket Mail connection)' },
            { value: 'smtp', label: 'My email server' },
            { value: 'none', label: 'No email' },
          ]} />
        </SettingRow>
        {!mailPossible && <CoreHint />}
        {via === 'mail' && <>
          <div className={`conn-status ${f.mail_configured ? 'ok' : 'bad'}`}><span className="dot" />
            {f.mail_configured ? `Pocket Mail is connected${f.mail_via === 'core' ? ' through Pocket Core' : ''}. People see your own address as the sender.` : `Pocket Mail is not connected${f.mail_detail ? `: ${f.mail_detail}` : ''}. Switch it on under Connected apps.`}
          </div>
          <SettingRow title="Send from" help="One of your Pocket Mail addresses. Empty = your default account.">
            <input type="email" value={f.mail_from} onChange={e => setF({ ...f, mail_from: e.target.value })} placeholder="you@example.com" />
          </SettingRow>
        </>}
        {via === 'smtp' && <div className="grid">
          <div className="two-col tight">
            <Field label="Server"><input value={f.smtp_host} onChange={e => setF({ ...f, smtp_host: e.target.value })} placeholder="smtp.gmail.com" /></Field>
            <Field label="Port"><input type="number" value={f.smtp_port || ''} onChange={e => setF({ ...f, smtp_port: Number(e.target.value) })} placeholder="587" /></Field>
          </div>
          <div className="two-col tight">
            <Field label="User name"><input value={f.smtp_user} onChange={e => setF({ ...f, smtp_user: e.target.value })} autoComplete="off" /></Field>
            <Field label="Password" help="For Gmail: an app password. Stored on the server, shown masked."><input type="password" value={f.smtp_password} onChange={e => setF({ ...f, smtp_password: e.target.value })} autoComplete="new-password" /></Field>
          </div>
          <div className="two-col tight">
            <Field label="From address"><input type="email" value={f.smtp_from} onChange={e => setF({ ...f, smtp_from: e.target.value })} placeholder="you@example.com" /></Field>
            <Field label="From name" help="Empty = your name."><input value={f.smtp_from_name} onChange={e => setF({ ...f, smtp_from_name: e.target.value })} /></Field>
          </div>
          <Field group label="Security"><Segmented size="sm" value={f.smtp_tls} onChange={v => setF({ ...f, smtp_tls: v })} options={[{ value: 'starttls', label: 'STARTTLS (587)' }, { value: 'tls', label: 'TLS (465)' }, { value: 'none', label: 'None' }]} /></Field>
        </div>}
        {via === 'none' && <div className="callout info"><Icon name="info" size={15} /><div>Nothing is emailed. After sending, copy each person’s link from the document page and share it however you like — a message, WhatsApp, in person. People with an account here also find it under To sign.</div></div>}
      </Section>
      <Section title="The signed PDF" icon="file-check">
        <SettingRow title="Attach the signed PDF" help="To the “everyone signed” email (up to 15 MB). There is always a download link too.">
          <Switch checked={f.attach_signed} onChange={v => setF({ ...f, attach_signed: v })} label="Attach the PDF" />
        </SettingRow>
      </Section>
      <div className="row wrap">
        <button type="button" className="btn primary" onClick={() => save()} disabled={busy}>Save changes</button>
        {via !== 'none' && <button type="button" className="btn" onClick={testMail} disabled={testing}><Icon name="mail" size={15} />{testing ? 'Sending…' : 'Send me a test email'}</button>}
        {via === 'smtp' && <><button type="button" className="btn" onClick={() => run('smtp', f.smtp_host, f.smtp_password)} disabled={!f.smtp_host}>Check the server</button>{status('smtp')}</>}
      </div>
      {via !== 'none' && <p className="muted small">Save first, then send the test.</p>}
    </div>
  )
}

function Notifications() {
  const { f, setF, save, busy } = useSettingsForm()
  const { run, status } = useTester()
  if (!f) return <Loading />
  const sw = (k: keyof SettingsT, title: string, help: string) => <SettingRow title={title} help={help}><Switch checked={!!f[k]} onChange={v => setF({ ...f, [k]: v } as SettingsT)} label={title} /></SettingRow>
  return (
    <div className="stack loose">
      <Section title="Push" icon="bell" actions={<span className={`badge ${f.notify_configured ? 'ok' : ''}`}>{f.notify_configured ? 'on' : 'not set'}</span>}
        sub={<>Where messages go: Pocket Alerts or an Apprise gateway (<code>…/notify/&lt;key&gt;</code>), an ntfy topic URL, or any webhook that takes JSON.</>}>
        <SettingRow title="URL" stack><input value={f.notify_url} onChange={e => setF({ ...f, notify_url: e.target.value })} placeholder="http://alerts:8000/notify/sign" /></SettingRow>
        <SettingRow title="Format"><Segmented value={f.notify_format} onChange={v => setF({ ...f, notify_format: v })} options={[{ value: 'apprise', label: 'Apprise' }, { value: 'ntfy', label: 'ntfy' }, { value: 'json', label: 'JSON' }]} size="sm" /></SettingRow>
      </Section>
      <Section title="Tell me when" icon="send" sub="About documents you sent. One push each, never twice for the same thing.">
        {sw('notify_signed', 'Someone signs', 'Each person who signs, approves or reads it.')}
        {sw('notify_completed', 'Everyone is done', 'The signed PDF is ready.')}
        {sw('notify_declined', 'Someone declines', 'With the reason they gave.')}
        {sw('notify_expired', 'It expires', 'The deadline passed before everyone signed.')}
        {sw('notify_opened', 'Someone opens it', 'The first time each person opens their link. Can be a lot.')}
      </Section>
      <div className="row wrap">
        <button type="button" className="btn primary" onClick={() => save()} disabled={busy}>Save changes</button>
        <button type="button" className="btn" onClick={() => run('notify', f.notify_url, '', { format: f.notify_format })} disabled={!f.notify_url}><Icon name="bell" size={15} />Send a test</button>
        {status('notify')}
      </div>
    </div>
  )
}

const APPS: { slug: AppSlug; name: string; icon: string; title: string; sub: string; token: string; port: string }[] = [
  { slug: 'contacts', name: 'Pocket Contacts', icon: 'users', title: 'Pocket Contacts — who signs', sub: 'Pick the people who sign from your contacts while you type their name.', token: 'Pocket Contacts → Settings → API tokens', port: '8191' },
  { slug: 'mail', name: 'Pocket Mail', icon: 'mail', title: 'Pocket Mail — emails from your own address', sub: 'Invitations, reminders and the signed PDF go out from one of your own mail accounts and land in your Sent folder. Choose it under Email.', token: 'Pocket Mail → Settings → API tokens', port: '8208' },
  { slug: 'documents', name: 'Pocket Documents', icon: 'archive', title: 'Pocket Documents — your archive', sub: 'Start from a PDF in your archive, and file the signed PDF there.', token: 'Pocket Documents → Settings → API tokens', port: '8183' },
  { slug: 'files', name: 'Pocket Files', icon: 'folder', title: 'Pocket Files — your files', sub: 'Start from a PDF in your files, and save the signed PDF into a folder.', token: 'Pocket Files → Settings → API & shortcuts', port: '8187' },
  { slug: 'tasks', name: 'Pocket Tasks', icon: 'check-square', title: 'Pocket Tasks — don’t forget to sign', sub: 'A “Sign …” task when someone here sends you a document (ticked when you sign), and a follow-up for what you sent.', token: 'Pocket Tasks → Settings → API tokens', port: '8184' },
  { slug: 'invoicing', name: 'Pocket Invoicing', icon: 'receipt', title: 'Pocket Invoicing — invoices to sign', sub: 'Send an invoice for signing: accepting a quote, a delivery note, work done.', token: 'Pocket Invoicing → Settings → API tokens', port: '8168' },
]

function Integrations() {
  const { f, setF, save, busy } = useSettingsForm()
  const { run, status } = useTester()
  if (!f) return <Loading />
  const coreOn = f.core_configured && f.core_registered !== false
  const eff = (m: ConnMode): ConnMode => !coreOn && m === 'core' ? 'off' : m
  const set = (k: string, v: string) => setF({ ...f, [k]: v } as SettingsT)
  return (
    <div className="stack loose">
      <div className="callout info"><Icon name="info" size={15} /><div>These connections are yours. Through <b>Pocket Core</b> Sign acts as you in your own Pocket apps with nothing to paste (switch it off for yourself in Pocket Core → Settings → Apps acting for me); <b>Direct</b> uses a URL and an API token you enter.{!coreOn && <CoreHint />}</div></div>
      {APPS.map(a => {
        const mode = f[`${a.slug}_mode`]
        const via = f[`${a.slug}_via`]
        const on = eff(mode) !== 'off'
        return (
          <Section key={a.slug} title={a.title} icon={a.icon} actions={connBadge(eff(mode), via)} sub={a.sub}>
            <Connection app={a.name} mode={mode} via={via} detail={f[`${a.slug}_detail`]} core={coreOn} hasToken={!!f[`${a.slug}_token`]}
              onMode={m => save({ [`${a.slug}_mode`]: m } as Partial<SettingsT>)} onDisconnect={() => save({ [`${a.slug}_url`]: '', [`${a.slug}_token`]: '' } as Partial<SettingsT>)}
              test={<><button type="button" className="btn sm" onClick={() => run(a.slug, f[`${a.slug}_url`], f[`${a.slug}_token`])}>Test connection</button>{status(a.slug)}</>}
              direct={<div className="two-col tight">
                <Field label="URL" help="Inside Docker use http://host.docker.internal:PORT or the service name."><input value={f[`${a.slug}_url`]} onChange={e => set(`${a.slug}_url`, e.target.value)} placeholder={`http://host.docker.internal:${a.port}`} /></Field>
                <Field label="API token" help={a.token}><input value={f[`${a.slug}_token`]} onChange={e => set(`${a.slug}_token`, e.target.value)} autoComplete="off" /></Field>
              </div>} />
            {a.slug === 'documents' && on && <div className="mt">
              <SettingRow title="File every signed PDF" help="When everyone is done, the signed PDF goes into your archive by itself. Off: use “Save there” on a document.">
                <Switch checked={f.documents_auto} disabled={!via} onChange={v => save({ documents_auto: v })} label="File signed PDFs" /></SettingRow>
              <SettingRow title="Tags" help="Given to each filed PDF, comma separated.">
                <input value={f.documents_tags} disabled={!via} onChange={e => setF({ ...f, documents_tags: e.target.value })} onBlur={() => save({ documents_tags: f.documents_tags })} placeholder="signed" /></SettingRow>
            </div>}
            {a.slug === 'files' && on && <div className="mt">
              <SettingRow title="Save every signed PDF" help="Into this folder of your files, when everyone is done.">
                <Switch checked={f.files_auto} disabled={!via} onChange={v => save({ files_auto: v })} label="Save signed PDFs" /></SettingRow>
              <SettingRow title="Folder" help="In My files; made if it is not there.">
                <input value={f.files_folder} disabled={!via} onChange={e => setF({ ...f, files_folder: e.target.value })} onBlur={() => save({ files_folder: f.files_folder })} placeholder="Signed" /></SettingRow>
            </div>}
            {a.slug === 'tasks' && on && <div className="mt">
              <SettingRow title="A task when something waits for my signature" help="“Sign …” with the deadline as the due date; ticked by itself when you sign.">
                <Switch checked={f.tasks_inbox} disabled={!via} onChange={v => save({ tasks_inbox: v })} label="Tasks to sign" /></SettingRow>
              <SettingRow title="A follow-up for what I send" help="“Check that … got signed” on the deadline, ticked when everyone is done.">
                <Switch checked={f.tasks_followup} disabled={!via} onChange={v => save({ tasks_followup: v })} label="Follow-up tasks" /></SettingRow>
            </div>}
          </Section>
        )
      })}
      <Section title="Other Pocket apps" icon="layers" sub="Sign offers your documents to the rest of the box through Pocket Core: Pocket AI answers “what is waiting for my signature?”, Pocket Day writes signed documents into your journal, Pocket Invoicing can send an invoice for signing. Switched off until you allow them in Pocket Core → Links.">
        <dl className="set-dl">
          <div><dt>signing:read</dt><dd className="muted">What you sent and who signed it, what waits for you, each document’s history and the signed PDFs.</dd></div>
          <div><dt>signing:write</dt><dd className="muted">Send a PDF or one of your templates for signing, remind and cancel — only what that app sent itself.</dd></div>
        </dl>
      </Section>
      <div className="row"><button type="button" className="btn primary" onClick={() => save()} disabled={busy}>Save changes</button></div>
    </div>
  )
}

function AITab() {
  const { f, setF, save, busy } = useSettingsForm()
  const { run, status } = useTester()
  const { data: ai } = useAsync(() => api.get<{ ready: boolean; provider: string; detail: string }>(`${V1}/ai/status`), [])
  if (!f) return <Loading />
  const coreOn = f.core_configured && f.core_registered !== false
  const shown = !coreOn && f.ai_provider === 'pocket' ? 'openai' : (f.ai_provider || 'auto')
  return (
    <div className="stack loose">
      <Section title="What the AI does" icon="sparkles" sub="Only when you ask: a summary of a document in plain words (who, money, dates, what each side agrees to, what is worth a second look), an explanation before you sign something sent to you, boxes placed on the signature lines for you, and a short invitation message. The words of the PDF go to the AI you choose here; people signing from a link never use your AI.">
        {ai && (ai.ready ? <p className="muted small row ai-ready"><Icon name="sparkles" size={13} />{ai.provider === 'pocket' ? 'Pocket AI' : 'Your OpenAI key'} is ready.</p>
          : <div className="callout info"><Icon name="info" size={15} /><div>No AI connected{ai.detail ? ` (${ai.detail})` : ''}. Everything else works without it.{!coreOn && <CoreHint />}</div></div>)}
      </Section>
      <Section title="Provider" icon="sparkles">
        <div className="grid">
          <Field group label="Who reads" help="Automatic prefers your enabled Pocket AI connection; without one it uses your OpenAI settings.">
            <Select ariaLabel="AI provider" value={shown} onChange={v => setF({ ...f, ai_provider: v as SettingsT['ai_provider'] })} options={[{ value: 'auto', label: coreOn ? 'Automatic — prefer Pocket AI' : 'Automatic' }, { value: 'pocket', label: 'Pocket AI', disabled: !coreOn, hint: coreOn ? undefined : 'needs Pocket Core' }, { value: 'openai', label: 'OpenAI / compatible API' }]} />
          </Field>
          {!coreOn && <CoreHint />}
          {coreOn && shown !== 'openai' && <PocketModelSelect value={f.ai_pocket_model || ''} onChange={v => setF({ ...f, ai_pocket_model: v })} />}
          {(shown === 'openai' || (!coreOn && shown === 'auto')) && <>
            <Field label="OpenAI API key" help="platform.openai.com → API keys. Stored on the server; shown masked."><input value={f.openai_api_key} onChange={e => setF({ ...f, openai_api_key: e.target.value })} autoComplete="off" placeholder="sk-…" /></Field>
            <div className="two-col tight">
              <Field label="Model" help="Default gpt-4o-mini."><input value={f.openai_model} onChange={e => setF({ ...f, openai_model: e.target.value })} placeholder="gpt-4o-mini" /></Field>
              <Field label="Base URL (optional)" help="Ollama, LM Studio, OpenRouter…"><input value={f.openai_base_url} onChange={e => setF({ ...f, openai_base_url: e.target.value })} placeholder="https://api.openai.com/v1" /></Field>
            </div>
          </>}
        </div>
      </Section>
      <div className="row wrap">
        <button type="button" className="btn primary" onClick={() => save()} disabled={busy}>Save changes</button>
        {(shown === 'openai' || (!coreOn && shown === 'auto')) && <><button type="button" className="btn" onClick={() => run('openai', f.openai_base_url, f.openai_api_key)} disabled={!f.openai_api_key}>Test the OpenAI key</button>{status('openai')}</>}
      </div>
    </div>
  )
}

function Connection({ app, mode: saved, via, detail, core, onMode, onDisconnect, hasToken, test, direct }: {
  app: string; mode: ConnMode; via: string; detail: string; core: boolean; onMode: (m: ConnMode) => void; onDisconnect: () => void
  hasToken: boolean; test: React.ReactNode; direct: React.ReactNode
}) {
  const [advanced, setAdvanced] = useState(saved === 'direct')
  const mode: ConnMode = !core && saved === 'core' ? 'off' : saved
  const ok = via !== '' && mode !== 'off'
  const showDirect = !core || mode === 'direct' || advanced
  const line = mode === 'off' ? `Off: Sign does not talk to ${app}.`
    : mode === 'core' ? (ok ? `Connected through Pocket Core, as you${detail ? ` (${detail})` : ''}. Nothing to fill in; switch it off for yourself in Pocket Core → Settings → Apps acting for me.` : `Not connected: ${detail}.`)
    : (ok ? `Direct connection with your own ${app} URL and token; use Test connection to check it.` : `Not connected: ${detail || 'add the URL and a token'}.`)
  return (
    <div className="conn-block">
      <div className="conn-mode">
        <Segmented size="sm" value={mode} onChange={m => onMode(m as ConnMode)} options={[
          { value: 'core', label: 'Pocket Core', title: core ? 'Through Pocket Core: per person, nothing to paste' : 'Needs Pocket Core: there is none on this box', disabled: !core },
          ...(showDirect ? [{ value: 'direct', label: 'Direct', title: 'Your own URL and API token' }] : []),
          { value: 'off', label: 'Off' },
        ]} />
        {!showDirect && <button type="button" className="conn-advanced" onClick={() => setAdvanced(true)}>Advanced: connect directly with a URL and key</button>}
      </div>
      <div className={`conn-status ${mode === 'off' ? '' : ok ? 'ok' : 'bad'}`}><span className="dot" />{line}</div>
      {mode === 'direct' && <>
        {direct}
        <div className="row wrap">{test}{hasToken && <button type="button" className="btn sm ghost danger-text" onClick={onDisconnect} title="Remove the saved URL and token">Disconnect</button>}</div>
      </>}
      {mode === 'core' && <div className="row wrap">{test}</div>}
    </div>
  )
}

const connBadge = (mode: ConnMode, via: string) => mode === 'off' ? <span className="badge">off</span>
  : via ? <span className="badge ok">{via === 'core' ? 'Pocket Core' : 'direct'}</span>
  : <span className="badge warn">not connected</span>

function Users() {
  const { user, users, reloadMeta, status } = useApp()
  const { toast } = useToast()
  const [edit, setEdit] = useState<Partial<User> | null>(null)
  const [del, setDel] = useState<User | null>(null)
  const isAdmin = user?.role === 'admin'
  const run = async (fn: () => Promise<unknown>, msg: string) => { try { await fn(); await reloadMeta(); toast(msg) } catch (e) { toast((e as Error).message, 'err') } }
  return (
    <Section title="People on this box" actions={isAdmin && <button type="button" className="btn primary sm" onClick={() => setEdit({ role: 'member' })}><Icon name="plus" size={14} />Add person</button>}
      sub="Everyone signs in with their own account and sends their own documents, with their own connections. Admins manage accounts; they do not see anyone else’s documents. When you send something to someone here, it also waits for them under To sign.">
      <div className="set-people">
        {users.map(u => (
          <div key={u.id} className="set-person">
            <Avatar name={u.name} email={u.email} size={34} />
            <div className="grow">
              <div className="set-person-name">{u.name || <span className="muted">—</span>}{u.id === user?.id && <span className="badge">you</span>}{u.role === 'admin' && <span className="badge accent">admin</span>}</div>
              <div className="muted small ellipsis">{u.email}</div>
            </div>
            {isAdmin && <span className="row" style={{ justifyContent: 'flex-end' }}><button type="button" className="btn ghost sm" onClick={() => setEdit(u)}>Edit</button>{u.id !== user?.id && <button type="button" className="btn ghost sm danger-text" onClick={() => setDel(u)}>Remove</button>}</span>}
          </div>
        ))}
      </div>
      {status?.auth_mode !== 'local' && <p className="muted small mt">Auth mode is <code>{status?.auth_mode}</code>: users are created automatically on first visit; passwords are not used here.</p>}
      {edit && <UserModal user={edit} local={status?.auth_mode === 'local'} onClose={() => setEdit(null)} onSaved={() => { setEdit(null); reloadMeta() }} />}
      {del && <Confirm confirmLabel="Remove" title={`Remove ${del.name || del.email}?`} message="Their account is deleted together with their documents and signatures." onCancel={() => setDel(null)} onConfirm={() => { const d = del; setDel(null); run(() => api.del(`${V1}/users/${d.id}`), 'User removed') }} />}
    </Section>
  )
}

function UserModal({ user, local, onClose, onSaved }: { user: Partial<User>; local: boolean; onClose: () => void; onSaved: () => void }) {
  const { toast } = useToast()
  const [f, setF] = useState({ name: user.name || '', email: user.email || '', password: '', role: user.role || 'member' })
  const [busy, setBusy] = useState(false)
  const save = async (e: React.FormEvent) => {
    e.preventDefault(); setBusy(true)
    try { if (user.id) await api.put(`${V1}/users/${user.id}`, f); else await api.post(`${V1}/users`, f); toast(user.id ? 'User saved' : 'User added'); onSaved() } catch (e) { toast((e as Error).message, 'err') } finally { setBusy(false) }
  }
  return (
    <Modal title={user.id ? 'Edit person' : 'Add a person'} onClose={onClose} size="sm">
      <form onSubmit={save} className="grid" style={{ gap: 14 }}>
        <Field label="Name"><input value={f.name} onChange={e => setF({ ...f, name: e.target.value })} autoFocus required maxLength={60} /></Field>
        <Field label="Email" help="Used to sign in, and to find what others send them."><input type="email" value={f.email} onChange={e => setF({ ...f, email: e.target.value })} required /></Field>
        {local && <Field label={user.id ? 'New password (leave empty to keep)' : 'Password'} help="At least 8 characters."><input type="password" value={f.password} onChange={e => setF({ ...f, password: e.target.value })} minLength={user.id ? 0 : 8} required={!user.id} autoComplete="new-password" /></Field>}
        <Field group label="Role"><Segmented value={f.role} onChange={v => setF({ ...f, role: v })} options={[{ value: 'member', label: 'Member' }, { value: 'admin', label: 'Admin' }]} /></Field>
        <div className="form-actions"><button type="button" className="btn" onClick={onClose}>Cancel</button><button className="btn primary" disabled={busy}>{user.id ? 'Save' : 'Add person'}</button></div>
      </form>
    </Modal>
  )
}

function Profile() {
  const { user, setUser, status } = useApp()
  const { toast } = useToast()
  const [f, setF] = useState({ name: user?.name || '', email: user?.email || '', current_password: '', new_password: '' })
  const [busy, setBusy] = useState(false)
  const save = async (e: React.FormEvent) => {
    e.preventDefault(); setBusy(true)
    try { setUser(await api.put(`${V1}/auth/me`, f)); setF(x => ({ ...x, current_password: '', new_password: '' })); toast('Profile saved') } catch (e) { toast((e as Error).message, 'err') } finally { setBusy(false) }
  }
  return (
    <form onSubmit={save} className="stack loose">
      <div className="set-profile">
        <Avatar name={user?.name} email={user?.email} size={56} />
        <div className="grow"><h3>{user?.name || user?.email}</h3><p className="muted small">{user?.email} · {user?.role}</p></div>
      </div>
      <Section title="You" sub="Your name goes on the signing emails and the certificate; documents sent to your email wait for you under To sign.">
        <div className="stack">
          <Field label="Name"><input value={f.name} onChange={e => setF({ ...f, name: e.target.value })} /></Field>
          <Field label="Email"><input type="email" value={f.email} onChange={e => setF({ ...f, email: e.target.value })} /></Field>
        </div>
      </Section>
      {status?.auth_mode === 'local' && <Section title="Password" sub="Leave empty to keep the current one."><div className="stack">
        <Field label="Current password"><input type="password" value={f.current_password} onChange={e => setF({ ...f, current_password: e.target.value })} autoComplete="current-password" /></Field>
        <Field label="New password" help="At least 8 characters."><input type="password" value={f.new_password} onChange={e => setF({ ...f, new_password: e.target.value })} autoComplete="new-password" /></Field>
      </div></Section>}
      <div className="row"><button className="btn primary" disabled={busy}>Save changes</button></div>
    </form>
  )
}

function Tokens() {
  const { toast } = useToast()
  const { settings } = useApp()
  const { data, reload } = useAsync(() => api.get<APIToken[]>(`${V1}/tokens`), [])
  const [name, setName] = useState('')
  const [fresh, setFresh] = useState('')
  const [del, setDel] = useState<APIToken | null>(null)
  const create = async (e: React.FormEvent) => {
    e.preventDefault()
    try { const r = await api.post<{ token: string }>(`${V1}/tokens`, { name: name || 'token' }); setFresh(r.token); setName(''); reload() } catch (e) { toast((e as Error).message, 'err') }
  }
  const base = settings?.base_url || window.location.origin
  return (
    <div className="stack loose">
      <Section title="Personal tokens" icon="key" sub={<>Use as <code>Authorization: Bearer &lt;token&gt;</code>. A token acts as you: it can read and change everything, feed a Homepage widget (<code>GET /api/v1/summary</code>) or send a PDF for signing from a script. See <code>docs/api.md</code>.</>}>
        <form onSubmit={create} className="row mb"><input value={name} onChange={e => setName(e.target.value)} placeholder="Token name (e.g. Homepage)" /><button className="btn primary"><Icon name="plus" size={15} />Create</button></form>
        {fresh && <div className="set-fresh mb"><div className="row"><Icon name="check-circle" size={16} /><b>Copy it now — it is shown once.</b></div><pre className="mono">{fresh}</pre></div>}
        {data && data.length > 0 ? (
          <table className="table compact">
            <thead><tr><th>Name</th><th>Prefix</th><th>Last used</th><th>Created</th><th /></tr></thead>
            <tbody>{data.map(t => <tr key={t.id}><td>{t.name}</td><td className="mono">{t.prefix}…</td><td className="muted">{t.last_used_at ? fmtDateTime(t.last_used_at) : 'never'}</td><td className="muted">{fmtDateTime(t.created_at)}</td><td className="right"><button type="button" className="btn ghost sm danger-text" onClick={() => setDel(t)}>Revoke</button></td></tr>)}</tbody>
          </table>
        ) : <p className="muted">No tokens yet.</p>}
        {del && <Confirm confirmLabel="Revoke" title={`Revoke “${del.name}”?`} message="Anything using this token stops working immediately." onCancel={() => setDel(null)} onConfirm={async () => { await api.del(`${V1}/tokens/${del.id}`); setDel(null); reload() }} />}
      </Section>
      <Section title="Endpoints" icon="code" sub={<>At <code>{base}/api/v1</code>.</>}>
        <dl className="set-dl">
          <div><dt><code>GET /summary</code></dt><dd className="muted">What waits for your signature, what waits for others, drafts and what got signed — for Homepage or a morning Shortcut.</dd></div>
          <div><dt><code>POST /documents</code></dt><dd className="muted"><code>{'{"title":"NDA","pdf_base64":"…","recipients":[{"name":"Ana","email":"ana@example.com"}],"auto_fields":true,"send":true}'}</code> — send a PDF for signing in one call.</dd></div>
          <div><dt><code>POST /templates/{'{id}'}/use</code></dt><dd className="muted"><code>{'{"people":[{"recipient_id":7,"name":"Ana","email":"ana@example.com"}],"send":true}'}</code> — send a template.</dd></div>
          <div><dt><code>GET /documents/{'{id}'}/signed.pdf</code></dt><dd className="muted">The signed PDF once everyone is done.</dd></div>
          <div><dt><code>GET /day/YYYY-MM-DD</code></dt><dd className="muted">One day of signing — what Pocket Day reads.</dd></div>
        </dl>
      </Section>
    </div>
  )
}

function Data() {
  const { toast } = useToast()
  const { user } = useApp()
  const [busy, setBusy] = useState(false)
  const importJSON = async (file: File) => {
    setBusy(true)
    try { const r = await api.post<Record<string, number>>(`${V1}/import`, JSON.parse(await file.text())); toast('Imported: ' + (Object.entries(r).map(([k, v]) => `${v} ${k}`).join(', ') || 'nothing new')); announceChange() } catch (e) { toast((e as Error).message, 'err') } finally { setBusy(false) }
  }
  return (
    <div className="stack loose">
      {user?.role === 'admin' && <Section title="Database backup" icon="database" sub="The whole box, every account — admins only.">
        <p className="muted">A consistent copy of the SQLite database (<code>VACUUM INTO</code>). The PDFs themselves are files next to it in the data directory (<code>files/</code>): back up the whole directory. Restore by stopping the app and putting both back.</p>
        <a className="btn primary" href={`${V1}/backup`}><Icon name="download" size={15} />Download database</a>
      </Section>}
      <Section title="Export & import" icon="archive" sub="Everything of yours as one JSON file (documents and templates with their PDFs, people, boxes, history and your saved signatures), or a list of your documents as CSV. Importing the same file twice adds nothing; signing links are not carried over.">
        <div className="row wrap"><a className="btn" href={`${V1}/export.json`}><Icon name="download" size={15} />Export JSON</a><a className="btn" href={`${V1}/export.csv`}><Icon name="download" size={15} />Documents as CSV</a><label className="btn"><Icon name="upload" size={15} />{busy ? 'Importing…' : 'Import JSON…'}<input type="file" accept="application/json,.json" hidden onChange={e => e.target.files?.[0] && importJSON(e.target.files[0])} /></label></div>
      </Section>
    </div>
  )
}

interface SealInfo { subject: string; issuer: string; not_after: string; uploaded: boolean }

function Seal() {
  const { toast } = useToast()
  const { f, setF, save, busy } = useSettingsForm()
  const { data, reload, error } = useAsync(() => api.get<SealInfo>(`${V1}/seal`), [])
  const [p12, setP12] = useState<File | null>(null)
  const [pw, setPw] = useState('')
  const [up, setUp] = useState(false)
  const [back, setBack] = useState(false)
  const upload = async () => {
    if (!p12) return
    setUp(true)
    try {
      const fd = new FormData(); fd.append('p12', p12); fd.append('password', pw)
      const res = await fetch(`${V1}/seal`, { method: 'POST', body: fd, credentials: 'same-origin' })
      const j = await res.json().catch(() => ({}))
      if (!res.ok) throw new Error(j.error || res.statusText)
      toast('Your certificate seals signed PDFs from now on'); setP12(null); setPw(''); reload()
    } catch (e) { toast(errMsg(e), 'err') } finally { setUp(false) }
  }
  return (
    <Section title="Digital seal" icon="seal" sub="Every signed PDF is sealed with a certificate: PDF readers show it was signed by this box and has not been changed since. The generated certificate is “unknown” to readers until you trust it; a certificate from a trusted authority (.p12) shows as trusted.">
      {f && <SettingRow title="Name on the seal" help="Shown by PDF readers as who sealed it.">
        <span className="row"><input value={f.seal_name} onChange={e => setF({ ...f, seal_name: e.target.value })} placeholder="Pocket Sign" /><button type="button" className="btn sm" onClick={() => save({ seal_name: f.seal_name })} disabled={busy}>Save</button></span>
      </SettingRow>}
      {error ? <p className="bad small">{error}</p> : !data ? <Loading /> : (
        <dl className="set-dl">
          <div><dt>Certificate</dt><dd>{data.uploaded ? 'Your own (uploaded)' : 'Made by this box'}</dd></div>
          {data.subject && <div><dt>Name</dt><dd><code>{data.subject}</code></dd></div>}
          {data.issuer && data.issuer !== data.subject && <div><dt>Issued by</dt><dd><code>{data.issuer}</code></dd></div>}
          {data.not_after && <div><dt>Valid until</dt><dd>{fmtDate(data.not_after)}</dd></div>}
        </dl>
      )}
      <div className="grid mt">
        <div className="two-col tight">
          <Field label="Your certificate (.p12 / .pfx)"><input type="file" accept=".p12,.pfx,application/x-pkcs12" onChange={e => setP12(e.target.files?.[0] || null)} /></Field>
          <Field label="Its password"><input type="password" value={pw} onChange={e => setPw(e.target.value)} autoComplete="off" /></Field>
        </div>
        <div className="row wrap">
          <button type="button" className="btn" onClick={upload} disabled={!p12 || up}><Icon name="upload" size={15} />{up ? 'Checking…' : 'Use this certificate'}</button>
          {data?.uploaded && <button type="button" className="btn ghost" onClick={() => setBack(true)}>Back to the generated one</button>}
        </div>
      </div>
      {back && <Confirm title="Use the generated certificate again?" danger={false} confirmLabel="Use it" message="PDFs already signed keep their seal. New ones are sealed with the certificate this box made." onCancel={() => setBack(false)}
        onConfirm={async () => { setBack(false); try { await api.del(`${V1}/seal`); reload(); toast('Back to the generated certificate') } catch (e) { toast(errMsg(e), 'err') } }} />}
    </Section>
  )
}

function About() {
  const { user, settings } = useApp()
  const { data, error } = useAsync(() => api.get<Record<string, unknown>>(`${V1}/settings/system`), [])
  const [keys, setKeys] = useState(false)
  if (error) return <div className="callout danger"><Icon name="alert" size={15} /><span>{error}</span></div>
  if (!data) return <Loading />
  const counts = (data.counts || {}) as Record<string, number>
  const core = (data.core || {}) as { configured?: boolean; registered?: boolean; url?: string; error?: string }
  const tiles: [string, number | undefined, string][] = [['Documents', counts.documents, 'file-text'], ['People asked', counts.recipients, 'users'], ['Boxes', counts.fields, 'edit'], ['History lines', counts.audit, 'activity']]
  const rows: [string, React.ReactNode][] = [
    ['Version', <code key="v">{String(data.version)}</code>],
    ['Uptime', String(data.uptime)],
    ['Runtime', `${String(data.go)} · ${String(data.os)}/${String(data.arch)}`],
    ['Time zone', String(data.timezone)],
    ['Sign-in', String(data.auth_mode)],
    ['Pocket Core', core.configured ? (core.registered ? <span key="c" className="ok">connected · {core.url}</span> : <span key="c" className="bad">{core.error || 'not registered yet'}</span>) : <span key="c" className="muted">not configured</span>],
    ['Signing links', <span key="s"><code>{settings?.signing_url || settings?.base_url || window.location.origin}/s/…</code>{settings?.public_listener ? ' · separate public listener' : ''}</span>],
    ['Database', <span key="db"><code>{String(data.db_path)}</code> · {fmtBytes(Number(data.db_bytes))}</span>],
    ['People', `${counts.users ?? 0} accounts on this box`],
  ]
  return (
    <div className="stack loose">
      <div className="set-about-hero">
        <img src="/favicon.svg" alt="" width={48} height={48} />
        <div>
          <h3>Pocket Sign</h3>
          <p className="muted small">Send a PDF to people to sign, or sign one yourself: signing links that work on any phone without an account, reminders, a history of who did what, and the signed PDF with a certificate, sealed so any change shows. One Go binary, one SQLite file, one volume.</p>
        </div>
      </div>
      <div className="set-stats">
        {tiles.map(([label, n, icon]) => (
          <div key={label} className="set-stat"><Icon name={icon} size={16} /><span className="set-stat-n tnum">{(n ?? 0).toLocaleString()}</span><span className="set-stat-l">{label}</span></div>
        ))}
      </div>
      <Section title="This server">
        <dl className="set-dl">
          {rows.map(([k, v]) => <div key={k}><dt>{k}</dt><dd>{v}</dd></div>)}
        </dl>
        {!settings?.public_listener && <p className="muted small mt">People outside your network can open signing links only if this address is reachable for them. Set <code>PUBLIC_URL</code> and <code>PUBLIC_PORT</code> to give the signing pages their own address while the rest of the app stays private.</p>}
      </Section>
      {user?.role === 'admin' && <Seal />}
      <div className="row wrap">
        <button type="button" className="btn" onClick={() => setKeys(true)}><Icon name="keyboard" size={15} />Keyboard shortcuts</button>
        <a className="btn" href="https://github.com/abjelosevic88/pocket-homelab-sign" target="_blank" rel="noreferrer"><Icon name="external" size={15} />Project on GitHub</a>
      </div>
      <p className="muted small">Open source (MIT). Part of the Pocket apps: Pocket Core connects them — Contacts, Mail, Documents, Files, Tasks, Invoicing, Pocket AI and more. Electronic signatures made here are simple electronic signatures: right for most everyday agreements; some documents (property sales, some official forms) may need a qualified signature by law.</p>
      {keys && <ShortcutsSheet onClose={() => setKeys(false)} />}
    </div>
  )
}
