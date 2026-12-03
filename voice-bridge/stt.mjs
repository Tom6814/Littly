const DG_URL = 'wss://api.deepgram.com/v1/listen'
const SILENCE_MS = 800
export class DeepgramSTT {
  constructor(key, handlers, WebSocketClass) {
    this.WebSocket = WebSocketClass; this.key = key; this.handlers = handlers; this.ws = null
    this.buf = []; this.interim = ''; this.silence = null
    this.pcm = []; this.pcmBytes = 0; this.closed = false; this.reconnect = null; this.count = 0; this.keep = null
  }
  connect() {
    const u = new URL(DG_URL)
    u.searchParams.set('model', 'nova-2')
    u.searchParams.set('language', 'zh')
    u.searchParams.set('smart_format', 'true'); u.searchParams.set('punctuate', 'true')
    u.searchParams.set('interim_results', 'true'); u.searchParams.set('utterances', 'true')
    u.searchParams.set('endpointing', '500'); u.searchParams.set('encoding', 'linear16')
    u.searchParams.set('sample_rate', '16000'); u.searchParams.set('channels', '1')
    const ws = new this.WebSocket(u.toString(), { headers: { Authorization: `Token ${this.key}` } })
    this.ws = ws
    ws.on('open', () => {
      if (this.closed || this.ws !== ws) { ws.close(); return }
      for (const chunk of this.pcm) ws.send(chunk)
      this.pcm = []; this.pcmBytes = 0
      this.handlers.onReady?.()
      this.count = 0; this.buf = []; this.interim = ''
      this.stopKeep(); this.keep = setInterval(() => {
        if (this.ws?.readyState === this.WebSocket.OPEN) this.ws.send(JSON.stringify({ type: 'KeepAlive' }))
      }, 5000)
    })
    ws.on('message', (d) => { if (!this.closed && this.ws === ws) this.onMessage(String(d)) })
    ws.on('error', () => { if (this.ws === ws && !this.closed) this.schedule() })
    ws.on('close', () => { if (this.ws !== ws) return; this.stopKeep(); if (!this.closed) { this.schedule(); this.handlers.onClose?.() } })
  }
  sendPCM(buf) {
    if (this.closed) return
    if (this.ws?.readyState === this.WebSocket.OPEN) this.ws.send(buf)
    else if (this.pcmBytes + buf.length <= 160000) { this.pcm.push(Buffer.from(buf)); this.pcmBytes += buf.length }
    else this.handlers.onError?.(new Error('audio_buffer_full'))
  }
  stopKeep() { if (this.keep) { clearInterval(this.keep); this.keep = null } }
  close() {
    this.closed = true; this.pcm = []; this.pcmBytes = 0; this.stopKeep()
    if (this.reconnect) clearTimeout(this.reconnect)
    if (this.silence) clearTimeout(this.silence)
    try { if (this.ws?.readyState === this.WebSocket.OPEN) { this.ws.send(JSON.stringify({ type: 'CloseStream' })); this.ws.close() } else this.ws?.terminate() } catch {}
  }
  schedule() {
    if (this.closed || this.reconnect) return
    if (this.count >= 5) { this.handlers.onError?.(new Error('识别服务连接失败，已放弃重连')); return }
    const delay = Math.min(1000 * 2 ** this.count, 16000); this.count++
    console.warn(`[deepgram] reconnect in ${delay}ms`)
    this.reconnect = setTimeout(() => { this.reconnect = null; try { this.ws?.terminate() } catch {}; this.connect() }, delay)
  }
  shown() { return (this.interim ? `${this.buf.join(' ')} ${this.interim}` : this.buf.join(' ')).trim() }
  flush() {
    if (this.silence) { clearTimeout(this.silence); this.silence = null }
    const text = this.shown(); this.buf = []; this.interim = ''
    if (text) this.handlers.onSentence?.(text)
  }
  arm() {
    if (this.silence) clearTimeout(this.silence)
    this.silence = setTimeout(() => this.flush(), SILENCE_MS)
  }
  onMessage(raw) {
    let m; try { m = JSON.parse(raw) } catch { return }
    if (m.type === 'Results') {
      const t = (m.channel?.alternatives?.[0]?.transcript || '').trim()
      if (m.is_final) { if (t) { this.buf.push(t); this.interim = '' } }
      else if (t) this.interim = t
      this.handlers.onInterim?.(this.shown()); this.arm()
    } else if (m.type === 'UtteranceEnd') this.flush()
  }
}
