import { spawn } from 'node:child_process'
import { mkdtemp, mkdir } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { createServer } from 'node:http'

// Controlled acceptance probe: two owned Chrome processes, one profile, one
// loopback fixture. No real accounts or application credentials are accessed.
const executable = process.env.LITTLY_TEST_CHROME
if (!executable) throw new Error('Set LITTLY_TEST_CHROME to an existing Chrome/Chromium executable')
const root = await mkdtemp(join(tmpdir(), 'littly-browser-profile-'))
const profile = join(root, 'persistent-profile')
await mkdir(profile)
const fixture = createServer((_req, res) => { res.writeHead(200, { 'Content-Type': 'text/html' }); res.end('<!doctype html><title>Owned persistence fixture</title>') })
await new Promise(resolve => fixture.listen(0, '127.0.0.1', resolve))
const origin = `http://127.0.0.1:${fixture.address().port}`
const pause = ms => new Promise(resolve => setTimeout(resolve, ms))
let current
class CDP {
  constructor(socket) { this.socket = socket; this.id = 0; this.pending = new Map(); socket.addEventListener('message', event => { const value = JSON.parse(event.data); const p = this.pending.get(value.id); if (p) { this.pending.delete(value.id); value.error ? p.reject(new Error(value.error.message)) : p.resolve(value.result) } }) }
  static async connect(url) { const socket = new WebSocket(url); await new Promise((resolve, reject) => { socket.addEventListener('open', resolve, { once: true }); socket.addEventListener('error', reject, { once: true }) }); return new CDP(socket) }
  send(method, params = {}) { const id = ++this.id; return new Promise((resolve, reject) => { this.pending.set(id, { resolve, reject }); this.socket.send(JSON.stringify({ id, method, params })); setTimeout(() => { const p = this.pending.get(id); if (p) { this.pending.delete(id); p.reject(new Error('CDP timeout: ' + method)) } }, 10000).unref() }) }
}
async function launch() {
  const child = spawn(executable, ['--headless=new', '--no-sandbox', '--disable-gpu', '--no-first-run', '--no-default-browser-check', '--remote-debugging-port=0', '--user-data-dir=' + profile, 'about:blank'], { stdio: ['ignore', 'ignore', 'pipe'] })
  current = child
  const exit = new Promise(resolve => child.once('exit', code => resolve(code)))
  const endpoint = await new Promise((resolve, reject) => { let log = ''; const timer = setTimeout(() => reject(new Error('Chrome startup timeout')), 15000); child.stderr.on('data', chunk => { log += chunk; const hit = log.match(/DevTools listening on (ws:\/\/[^\s]+)/); if (hit) { clearTimeout(timer); resolve(hit[1]) } }); child.once('error', reject); child.once('exit', code => { clearTimeout(timer); reject(new Error('Chrome exited before ready: ' + code)) }) })
  const browser = await CDP.connect(endpoint)
  const { targetId } = await browser.send('Target.createTarget', { url: origin })
  const port = new URL(endpoint).port
  let target
  for (let i = 0; i < 100; i++) { target = (await (await fetch(`http://127.0.0.1:${port}/json/list`)).json()).find(t => t.id === targetId); if (target?.webSocketDebuggerUrl) break; await pause(20) }
  if (!target) throw new Error('Fixture page target unavailable')
  const page = await CDP.connect(target.webSocketDebuggerUrl)
  for (let i = 0; i < 100; i++) { const r = await page.send('Runtime.evaluate', { expression: 'location.origin', returnByValue: true }); if (r.result.value === origin) break; if (i === 99) throw new Error('Fixture navigation did not settle'); await pause(20) }
  return { child, page, browser, async close() { await browser.send('Browser.close').catch(() => {}); await Promise.race([exit, pause(10000).then(() => { throw new Error('Chrome did not shut down') })]); page.socket.close(); browser.socket.close(); current = undefined } }
}
try {
  const first = await launch()
  await first.page.send('Runtime.evaluate', { expression: "localStorage.setItem('littly-fixture','survives-process-restart'); document.cookie='littly_fixture=retained; Max-Age=3600; SameSite=Lax; Path=/'; true", returnByValue: true })
  await first.close()
  const second = await launch()
  const response = await second.page.send('Runtime.evaluate', { expression: "JSON.stringify({value:localStorage.getItem('littly-fixture'),cookie:document.cookie})", returnByValue: true })
  const observed = JSON.parse(response.result.value)
  await second.close()
  if (observed.value !== 'survives-process-restart' || !observed.cookie.includes('littly_fixture=retained')) throw new Error('Persistent profile did not retain fixture storage')
  console.log(JSON.stringify({ pass: true, profile, localStorage: true, persistentCookie: true, processes: 2, scope: 'owned Chrome processes on test host; not Linux container or real-account acceptance' }))
} finally { if (current) current.kill('SIGTERM'); fixture.close() }
