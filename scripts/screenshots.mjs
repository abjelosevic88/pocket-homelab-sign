// README screenshots and a browser smoke test, against a demo instance (DEMO_DATA=true seeds three months of documents):
//
//   env -i PATH=$PATH HOME=$HOME DATA_DIR=/tmp/sign-demo DEMO_DATA=true AUTH_MODE=none PORT=18234 BASE_URL=http://127.0.0.1:18234 ./pocket-sign
//   CDP=http://127.0.0.1:19333 BASE=http://127.0.0.1:18234 node scripts/screenshots.mjs   # any Chrome with remote debugging
//   SHOTS=0 … node scripts/screenshots.mjs                                                  # checks only
// playwright-core comes from web/node_modules, or set PW_FROM to a package.json next to an install of it.
import { createRequire } from 'node:module'
import assert from 'node:assert/strict'

const require = createRequire(process.env.PW_FROM || new URL('../web/package.json', import.meta.url))
let pw
try { pw = require('playwright') } catch { pw = require('playwright-core') }
const { chromium } = pw
const base = process.env.BASE || 'http://127.0.0.1:18234'
const shots = process.env.SHOTS !== '0'
const dir = process.env.OUT || new URL('../docs/screenshots/', import.meta.url).pathname
const browser = process.env.CDP ? await chromium.connectOverCDP(process.env.CDP) : await chromium.launch()
const errors = []

async function session({ phone = false, dark = false } = {}) {
  const ctx = await browser.newContext({
    viewport: phone ? { width: 390, height: 844 } : { width: 1280, height: 800 },
    deviceScaleFactor: 2, isMobile: phone, hasTouch: phone, colorScheme: dark ? 'dark' : 'light',
  })
  const page = await ctx.newPage()
  page.on('pageerror', e => errors.push(`pageerror: ${e}`))
  page.on('console', m => { if (m.type() === 'error' && !/Failed to load resource|pocket-ask/.test(m.text())) errors.push(m.text()) })
  return { ctx, page }
}
async function go(page, path, wait = 1200) {
  await page.goto(base + path, { waitUntil: 'networkidle' })
  // headless Chrome freezes CSS fade-ins: show everything at once
  await page.addStyleTag({ content: '*, *::before, *::after { transition: none !important; animation: none !important; }' })
  await page.evaluate(() => document.fonts.ready)
  await page.waitForTimeout(wait)
}
async function shot(page, name) { if (shots) await page.screenshot({ path: dir + name + '.png' }) }
async function api(page, path) { return page.evaluate(p => fetch('/api/v1' + p).then(r => r.json()), path) }
async function noOverflow(page, where) {
  const w = await page.evaluate(() => [document.documentElement.scrollWidth, window.innerWidth])
  assert.ok(w[0] <= w[1] + 1, `${where}: the page is wider than the screen (${w[0]} > ${w[1]})`)
}

const { page: d } = await session()
await go(d, '/')
const all = (await api(d, '/documents?status=all&limit=100')).items
assert.ok(all.length >= 10, 'demo documents are there')
// the best examples: a pending document half signed, a draft with boxes placed
const pending = all.find(x => x.status === 'pending' && x.progress.done > 0 && x.progress.total > 1 && !/zakupu/.test(x.title)) || all.find(x => x.status === 'pending')
const draft = all.find(x => x.status === 'draft' && x.recipients.length > 1) || all.find(x => x.status === 'draft')
assert.ok(pending && draft, 'a pending document and a draft')

await shot(d, 'desktop-overview')
await go(d, `/documents/${draft.id}/edit`, 600)
await d.waitForSelector('.pdf-canvas.drawn', { timeout: 15000 })
await d.waitForTimeout(800)
await shot(d, 'desktop-editor')
await go(d, `/documents/${pending.id}`)
assert.ok((await d.content()).includes('History'), 'a document shows its history')
await shot(d, 'desktop-document')
for (const p of ['/documents', '/templates', '/new', '/check', '/settings/general', '/settings/signature', '/settings/email', '/settings/apps', '/settings/about']) {
  await go(d, p, 400)
  await noOverflow(d, p)
}

// signing on a phone, through the person's own link
const full = await api(d, `/documents/${pending.id}`)
const who = full.recipients.find(r => r.link && r.status !== 'done')
assert.ok(who, 'someone still has a link')
const { page: m } = await session({ phone: true })
await go(m, '/')
await noOverflow(m, 'phone overview')
await shot(m, 'phone-overview')
await go(m, new URL(who.link, base).pathname, 1500)
await m.waitForSelector('.pdf-canvas.drawn', { timeout: 15000 })
await noOverflow(m, 'phone sign')
await shot(m, 'phone-sign')

await browser.close()
if (errors.length) { console.error(errors.join('\n')); process.exit(1) }
console.log('ok', shots ? `screenshots in ${dir}` : '(checks only)')
