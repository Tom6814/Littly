// Littly voice call bridge:
// browser PCM16/16k -> Deepgram streaming STT -> her chat -> Fish streaming TTS.
// Ported from harness/packages/littly/voice-call/{deepgram,call-server}.ts.
import http from 'node:http'
import { loadVoiceConfig } from './config.mjs'
import { DeepgramSTT } from './stt.mjs'
import { CallSession } from './session.mjs'
import crypto from 'node:crypto'
import { WebSocket, WebSocketServer } from 'ws'

const PORT = Number(process.env.PORT || 3300)
const BRIDGE_TOKEN = process.env.LITTLY_BRIDGE_TOKEN || ''
const CORE = process.env.LITTLY_CORE_URL || 'http://memoh-server:8080'
const DG_KEY = process.env.DEEPGRAM_API_KEY || ''
const FISH_KEY = process.env.FISH_AUDIO_API_KEY || ''
const FISH_MODEL = process.env.FISH_AUDIO_MODEL || 's2.1-pro-free'
const FISH_REFERENCE = process.env.FISH_AUDIO_REFERENCE_ID || ''
const SECRET = process.env.VOICE_TOKEN_SECRET || ''

function verifyToken(token) {
  if (!SECRET || !token) return null
  const dot = token.lastIndexOf('.')
  if (dot <= 0 || dot === token.length - 1) return null
  const body = token.slice(0, dot), sig = token.slice(dot + 1)
  const want = crypto.createHmac('sha256', SECRET).update(body, 'utf8').digest('base64url')
  const a = Buffer.from(sig, 'base64url'), b = Buffer.from(want, 'base64url')
  if (a.length !== b.length || !crypto.timingSafeEqual(a, b)) return null
  try {
    const p = JSON.parse(Buffer.from(body, 'base64url').toString('utf8'))
    if (!p?.botId || !p?.sender || typeof p.exp !== 'number' || !Number.isFinite(p.exp) || p.exp <= Date.now()) return null
    return p
  } catch { return null }
}

function send(ws, obj) { if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify(obj)) }


async function fishStream(config, text, onChunk, signal) {
  const body = { text, temperature: config.temperature, top_p: 0.7, normalize: true, format: 'mp3', sample_rate: 44100,
    mp3_bitrate: 128, chunk_length: 300, min_chunk_length: 50, condition_on_previous_chunks: true,
    latency: 'balanced', prosody: { speed: config.speed } }
  if (config.reference_id) body.reference_id = config.reference_id
  const res = await fetch('https://api.fish.audio/v1/tts', {
    method: 'POST', redirect: 'error',
    headers: { Authorization: `Bearer ${config.fish_api_key}`, 'Content-Type': 'application/json', model: config.model },
    body: JSON.stringify(body), signal,
  })
  if (!res.ok) throw new Error(`Fish TTS 失败 (${res.status}): ${(await res.text()).slice(0, 200)}`)
  const reader = res.body?.getReader(); if (!reader) throw new Error('Fish TTS 无流')
  for (;;) { const { done, value } = await reader.read(); if (done) break; if (value?.length) onChunk(Buffer.from(value)) }
}

const wss = new WebSocketServer({ noServer: true })
const server = http.createServer((req, res) => {
  if (req.url === '/health') { res.writeHead(200, { 'Content-Type': 'application/json' }); return res.end(JSON.stringify({ ok: true, deepgram: !!DG_KEY, fish: !!FISH_KEY })) }
  res.writeHead(404); res.end('not found')
})
server.on('upgrade', (req, socket, head) => {
  const u = new URL(req.url || '/', 'http://x')
  if (u.pathname !== '/call') { socket.destroy(); return }
  wss.handleUpgrade(req, socket, head, (ws) => wss.emit('connection', ws, req))
})
wss.on('connection', async (ws, req) => {
  const u = new URL(req.url || '/', 'http://x')
  const payload = verifyToken(u.searchParams.get('token') || '')
  if (!payload) { send(ws, { type: 'error', message: '通话鉴权失败：令牌缺失或已过期' }); ws.close(4401); return }
  if (payload.botId !== 'owner' || payload.sender !== 'owner') { ws.close(4403); return }
  const handshake = new AbortController()
  const cancelHandshake = () => handshake.abort()
  ws.once('close', cancelHandshake)
  const stopHandshake = data => { try { if (JSON.parse(String(data)).type === 'stop') { handshake.abort(); ws.close() } } catch {} }
  ws.on('message', stopHandshake)
  let config
  try { config = await loadVoiceConfig(CORE, BRIDGE_TOKEN, AbortSignal.any([handshake.signal, AbortSignal.timeout(10000)])) }
  catch { if (ws.readyState === WebSocket.OPEN) { send(ws, { type: 'error', code: 'voice_config_unavailable' }); ws.close() }; return }
  finally { ws.off('message', stopHandshake); ws.off('close', cancelHandshake) }
  if (ws.readyState !== WebSocket.OPEN || handshake.signal.aborted) return
  if (!config.deepgram_api_key) { send(ws, { type: 'error', code: 'stt_not_configured' }); ws.close(); return }
  const callId = payload.callId || crypto.randomUUID()
  let openingSent = false
  const corePost = async (path, body, signal) => {
    const res = await fetch(CORE + path, { method: 'POST', redirect: 'error', signal,
      headers: { 'Content-Type': 'application/json', 'X-Littly-Bridge-Token': BRIDGE_TOKEN }, body: JSON.stringify(body) })
    const data = await res.json()
    if (!res.ok) throw new Error('core_call_failed')
    return data
  }
  let stt
  const session = new CallSession({ callId, sender: payload.sender, send: obj => send(ws, obj),
    turn: (body, signal) => corePost('/littly/api/call/turn', body, signal),
    speak: config.fish_api_key ? (text, onChunk, signal) => fishStream(config, text, onChunk, signal) : null,
    finish: async body => {
      stt.close()
      try { await corePost('/littly/api/call/ended', body, AbortSignal.timeout(15000)) } finally { ws.close() }
    },
  })
  stt = new DeepgramSTT(config.deepgram_api_key, {
    onReady: () => { if (!session.ended) { send(ws, { type: 'ready' }); if (!openingSent && payload.opening) { openingSent = true; session.enqueue(payload.opening, true) } } },
    onInterim: text => { if (!session.ended) send(ws, { type: 'stt_interim', text }) },
    onSentence: text => session.enqueue(text),
    onError: () => send(ws, { type: 'stt_error', code: 'stt_unavailable' }),
    onClose: () => { if (!session.ended) send(ws, { type: 'stt_reconnecting' }) },
  }, WebSocket)
  stt.connect()
  ws.on('message', (data, isBinary) => {
    if (session.ended) return
    if (isBinary) { stt.sendPCM(Buffer.from(data)); return }
    try { const o = JSON.parse(String(data)); if (o.type === 'stop') { stt.close(); void session.end() } else if (o.type === 'interrupt') session.interrupt() } catch {}
  })
  const end = () => { stt.close(); void session.end() }
  ws.on('close', end); ws.on('error', end)
})
server.listen(PORT, '0.0.0.0', () => console.log(`littly-voice-bridge listening on ${PORT} deepgram=${!!DG_KEY} fish=${!!FISH_KEY}`))
