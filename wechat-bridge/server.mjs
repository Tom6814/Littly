import http from 'node:http'
import fs from 'node:fs'
import path from 'node:path'
import { Client, extractText } from '@openilink/openilink-sdk-node'
import QRCode from 'qrcode'
import { WechatRuntime, BridgeError } from './runtime.mjs'

const CORE = process.env.LITTLY_CORE_URL || 'http://memoh-server:8080'
const DATA = process.env.BRIDGE_DATA || '/data/state.json'
const SECRET = process.env.LITTLY_BRIDGE_TOKEN || ''
let state = {}
try { state = JSON.parse(fs.readFileSync(DATA, 'utf8')) } catch (e) { if (e.code !== 'ENOENT') throw e }
const runtime = new WechatRuntime({
  state, extractText, encodeQr: text => QRCode.toDataURL(text, { width: 320, margin: 1 }),
  createClient: (token, { baseUrl, signal } = {}) => new Client(token, {
    ...(baseUrl ? { base_url: baseUrl } : {}),
    fetch_impl: (url, init = {}) => fetch(url, { ...init, redirect: 'error', signal: signal ? AbortSignal.any([signal, ...(init.signal ? [init.signal] : [])]) : init.signal }),
  }),
  persist: next => {
    fs.mkdirSync(path.dirname(DATA), { recursive: true })
    fs.writeFileSync(DATA + '.tmp', JSON.stringify(next), { mode: 0o600 }); fs.renameSync(DATA + '.tmp', DATA)
  },
  onBound: async body => {
    const res = await fetch(CORE + '/littly/api/channel/bind-owner', { method: 'POST', redirect: 'error', signal: AbortSignal.timeout(15000),
      headers: { 'Content-Type': 'application/json', 'X-Littly-Bridge-Token': SECRET }, body: JSON.stringify(body) })
    if (!res.ok) throw new BridgeError('owner_binding_failed', 502)
  },
  inbound: async (sender, text, signal) => {
    const res = await fetch(CORE + '/littly/api/channel/inbound', { method: 'POST', redirect: 'error', signal,
      headers: { 'Content-Type': 'application/json', 'X-Littly-Bridge-Token': SECRET },
      body: JSON.stringify({ channel: 'wechat', external_id: sender, owner_external_id: runtime.state.userId, name: '微信好友', text }),
    })
    if (!res.ok) throw new BridgeError('core_inbound_failed', 502)
    const data = await res.json(); return data.replied ? data.reply : ''
  },
})
function json(res, status, body) { res.writeHead(status, { 'Content-Type': 'application/json; charset=utf-8' }); res.end(JSON.stringify(body)) }
async function body(req) {
  let data = ''
  for await (const chunk of req) { data += chunk; if (data.length > 65536) throw new BridgeError('body_too_large', 413) }
  try { return data ? JSON.parse(data) : {} } catch { throw new BridgeError('invalid_json', 400) }
}
const server = http.createServer(async (req, res) => {
  const url = new URL(req.url, 'http://localhost')
  try {
    if (url.pathname === '/health') return json(res, 200, { ok: true, ...runtime.status() })
    if (!SECRET || req.headers['x-littly-bridge-token'] !== SECRET) return json(res, 401, { error: 'unauthorized' })
    if (url.pathname === '/qr/start' && req.method === 'POST') return json(res, 200, await runtime.startBind())
    if (url.pathname === '/qr/status' && req.method === 'GET') return json(res, 200, runtime.bindStatus(url.searchParams.get('session')))
    if (url.pathname === '/qr/cancel' && req.method === 'POST') { runtime.cancel((await body(req)).sessionId); return json(res, 200, { ok: true }) }
    if (url.pathname === '/status' && req.method === 'GET') return json(res, 200, runtime.status(url.searchParams.get('to')))
    if (url.pathname === '/config' && req.method === 'POST') return json(res, 200, runtime.setEnabled((await body(req)).enabled))
    if (url.pathname === '/friend-qr' && req.method === 'POST') return json(res, 200, await runtime.friendQr())
    if (url.pathname === '/logout' && req.method === 'POST') return json(res, 200, await runtime.logout())
    if (url.pathname === '/send' && req.method === 'POST') { const b = await body(req); return json(res, 200, await runtime.push(String(b.to || ''), String(b.text || ''))) }
    return json(res, 404, { error: 'not_found' })
  } catch (e) { return json(res, e.status || 500, { ok: false, error: e.code || 'bridge_failed' }) }
})
runtime.startMonitor()
server.listen(Number(process.env.PORT || 3200), process.env.HOST || '0.0.0.0')
