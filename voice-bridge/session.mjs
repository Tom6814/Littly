// The turn generation and AbortSignal cover core inference and speech synthesis.
// A late response from an interrupted turn cannot create a new TTS request.
export class CallSession {
  constructor({ send, turn, speak, finish, now = Date.now, callId, sender }) {
    Object.assign(this, { send, turn, speak, finish, now, callId, sender })
    this.started = now(); this.lines = []; this.queue = []; this.active = null; this.ended = false; this.generation = 0
  }
  enqueue(text, opening = false) {
    if (this.ended || !text.trim()) return
    if (this.queue.length >= 32) { this.send({ type: 'error', code: 'speech_queue_full' }); return }
    this.queue.push({ text, opening }); void this.drain()
  }
  interrupt() {
    ++this.generation; this.active?.abort(); this.active = null
    this.send({ type: 'tts_interrupted' }); void this.drain()
  }
  async drain() {
    if (this.active || this.ended || !this.queue.length) return
    const { text, opening } = this.queue.shift(), ac = new AbortController(), generation = this.generation
    this.active = ac
    const live = () => !this.ended && !ac.signal.aborted && generation === this.generation
    try {
      if (!opening) { this.lines.push(`对方: ${text}`); this.send({ type: 'stt_final', text }) }
      this.send({ type: 'ai_thinking' })
      const result = await this.turn({ content: text, call_id: this.callId, sender: this.sender, opening }, ac.signal)
      if (!live()) return
      const answer = result.reply?.trim()
      if (!answer) throw new Error('empty_call_reply')
      this.lines.push(`我: ${answer}`); this.send({ type: 'ai_text', text: answer })
      if (this.speak) {
        this.send({ type: 'tts_start' })
        await this.speak(answer, buf => { if (live()) this.send({ type: 'tts_chunk', audio: buf.toString('base64'), text: answer }) }, ac.signal)
        if (!live()) return
        this.send({ type: 'tts_chunk_end', text: answer })
      } else this.send({ type: 'tts_text', text: answer })
      if (result.end_call && live()) await this.end()
    } catch (e) { if (live()) this.send({ type: 'error', code: 'call_turn_failed' }) }
    finally { if (this.active === ac) this.active = null; if (!this.ended) void this.drain() }
  }
  async end() {
    if (this.ended) return
    this.ended = true; ++this.generation; this.queue.length = 0; this.active?.abort(); this.active = null
    this.send({ type: 'call_end', transcript: this.lines })
    try { await this.finish({ call_id: this.callId, sender: this.sender, duration_sec: Math.max(0, Math.round((this.now() - this.started) / 1000)), transcript: this.lines }) }
    catch { this.send({ type: 'error', code: 'call_save_failed' }) }
  }
}
