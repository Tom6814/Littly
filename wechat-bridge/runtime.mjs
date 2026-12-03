import crypto from 'node:crypto'

const WINDOW_MS = 24 * 60 * 60 * 1000
export class BridgeError extends Error {
  constructor(code, status = 409) { super(code); this.code = code; this.status = status }
}

// Every asynchronous callback belongs to a credential generation. SDK polling
// may finish after cancellation; stale results must never mutate current state.
export class WechatRuntime {
  constructor({ createClient, extractText, encodeQr, persist = () => {}, inbound, onBound = async () => {}, state = {}, now = Date.now }) {
    Object.assign(this, { createClient, extractText, encodeQr, persist, inbound, onBound, now })
    this.state = { enabled: true, botToken: '', botId: '', userId: '', baseUrl: '', contexts: {}, cursor: '', ...state }
    this.bindingUpdates = Promise.resolve(); this.sessions = new Map(); this.generation = 0; this.monitor = null; this.phase = 'stopped'
  }
  save() { this.persist(this.state) }
  notifyOwner(ownerExternalId, previousOwnerExternalId = '') {
    const body = { channel: 'wechat', owner_external_id: ownerExternalId, previous_external_id: previousOwnerExternalId }
    const task = this.bindingUpdates.catch(() => {}).then(async () => {
      try { await this.onBound(body); this.state.pendingOwnerSync = null; this.save() }
      catch (error) { this.state.pendingOwnerSync = body; this.save(); throw error }
    })
    this.bindingUpdates = task
    return task
  }
  current(handle) { return this.monitor === handle && !handle.abort.signal.aborted }
  cancel(sessionId) {
    const st = this.sessions.get(sessionId)
    if (st) { st.cancelled = true; st.status = 'cancelled'; st.abort.abort() }
  }
  cancelAll() { for (const id of this.sessions.keys()) this.cancel(id) }
  prune() {
    for (const [id, st] of this.sessions) {
      if (this.now() >= st.expiresAt) { this.cancel(id); this.sessions.delete(id) }
    }
  }
  async startBind() {
    if (!this.state.enabled) throw new BridgeError('channel_disabled')
    this.prune(); this.cancelAll()
    const id = 'wx-' + crypto.randomUUID(), generation = ++this.generation
    const st = { status: 'wait', qrImg: '', error: '', expiresAt: this.now() + 300000, cancelled: false, abort: new AbortController() }
    this.sessions.set(id, st)
    const c = this.createClient('', { signal: st.abort.signal })
    const active = () => !st.cancelled && this.sessions.get(id) === st && generation === this.generation && this.state.enabled && this.now() < st.expiresAt
    let release
    const first = new Promise(resolve => { release = resolve })
    st.task = c.loginWithQr({
      on_qrcode: async img => { const qr = img.startsWith('data:') ? img : await this.encodeQr(img); if (active()) { st.qrImg = qr; st.status = 'wait' }; release() },
      on_scanned: () => { if (active()) st.status = 'scanned' },
      on_expired: () => { if (active()) st.status = 'expired' },
    }, 240000).then(async result => {
      if (!active()) return
      if (!result?.connected || !result.bot_token) throw new BridgeError('login_failed')
      const previous = this.state.userId
      this.stopMonitor()
      if (previous) await this.notifyOwner('', previous)
      if (!active()) return
      this.state = { ...this.state, botToken: result.bot_token, botId: result.bot_id || '', userId: result.user_id || '', baseUrl: result.base_url || '', contexts: {}, cursor: '' }
      this.save(); await this.notifyOwner(this.state.userId, previous)
      if (!active()) return
      st.status = 'confirmed'; st.result = { botId: this.state.botId, userId: this.state.userId }
      this.startMonitor()
    }).catch(e => { if (active()) { st.status = 'failed'; st.error = e.code || 'login_failed' } }).finally(release)
    let timer
    await Promise.race([first, new Promise(resolve => { timer = setTimeout(resolve, 20000) })]); clearTimeout(timer)
    return { sessionId: id, qrDataUrl: st.qrImg, expiresAt: new Date(st.expiresAt).toISOString() }
  }
  bindStatus(id) {
    this.prune(); const st = this.sessions.get(id)
    return st ? { status: st.status, qrImg: st.qrImg, error: st.error, expiresAt: new Date(st.expiresAt).toISOString(), result: st.result } : { status: 'failed', error: 'session_expired' }
  }
  stopMonitor() {
    const old = this.monitor; this.monitor = null
    if (old) old.abort.abort()
    this.phase = 'stopped'
  }
  startMonitor() {
    if (this.monitor || !this.state.enabled || !this.state.botToken) return
    const handle = { abort: new AbortController(), client: null }
    handle.client = this.createClient(this.state.botToken, { baseUrl: this.state.baseUrl, signal: handle.abort.signal })
    this.monitor = handle; this.phase = 'connecting'
    for (const [to, ctx] of Object.entries(this.state.contexts)) if (ctx?.token) handle.client.setContextToken(to, ctx.token)
    handle.task = handle.client.monitor(async msg => {
      if (!this.current(handle)) return
      const sender = msg.from_user_id || '', text = this.extractText(msg)
      if (!sender) return
      if (msg.context_token) { this.state.contexts[sender] = { token: msg.context_token, lastInboundAt: this.now() }; this.save() }
      if (text) {
        const reply = await this.inbound(sender, text, handle.abort.signal)
        if (this.current(handle) && reply) await this.push(sender, reply, handle)
      }
    }, {
      initial_buf: this.state.cursor,
      should_continue: () => this.current(handle),
      on_response: () => { if (this.current(handle)) this.phase = 'connected' },
      on_buf_update: cursor => { if (this.current(handle)) { this.state.cursor = cursor; this.save() } },
      on_error: () => { if (this.current(handle)) this.phase = 'error' },
      on_session_expired: () => { if (this.current(handle)) { this.stopMonitor(); this.phase = 'session_expired' } },
    }).catch(() => { if (this.current(handle)) this.phase = 'error' }).finally(() => { if (this.current(handle)) { this.monitor = null; if (this.phase !== 'error') this.phase = 'stopped' } })
  }
  async push(to, text, expected = this.monitor) {
    if (!this.state.enabled) throw new BridgeError('channel_disabled')
    if (!expected || !this.current(expected) || this.phase !== 'connected') throw new BridgeError('channel_disconnected')
    if (!to || !text.trim()) throw new BridgeError('invalid_message', 400)
    const ctx = this.state.contexts[to]
    if (!ctx?.token || !ctx.lastInboundAt || this.now() - ctx.lastInboundAt >= WINDOW_MS) throw new BridgeError('window_expired')
    expected.client.setContextToken(to, ctx.token)
    const clientId = await expected.client.push(to, text)
    if (!this.current(expected)) throw new BridgeError('account_changed')
    return { ok: true, clientId }
  }
  status(to) {
    const times = Object.values(this.state.contexts).map(c => Number(c?.lastInboundAt) || 0)
    const lastInboundAt = to ? Number(this.state.contexts[to]?.lastInboundAt) || 0 : Math.max(0, ...times)
    return { enabled: this.state.enabled, bound: !!this.state.botToken, status: this.phase, ilinkBotId: this.state.botId, ilinkUserId: this.state.userId, lastInboundAt, windowFresh: lastInboundAt > 0 && this.now() - lastInboundAt < WINDOW_MS }
  }
  setEnabled(enabled) {
    if (typeof enabled !== 'boolean') throw new BridgeError('invalid_enabled', 400)
    this.state.enabled = enabled
    if (!enabled) { ++this.generation; this.cancelAll(); this.stopMonitor() } else this.startMonitor()
    this.save(); return this.status()
  }
  async logout() {
    ++this.generation; this.cancelAll(); const old = this.monitor, previous = this.state.userId || this.state.pendingOwnerSync?.previous_external_id; this.stopMonitor()
    this.state = { enabled: this.state.enabled, botToken: '', botId: '', userId: '', baseUrl: '', contexts: {}, cursor: '' }; this.save()
    if (previous) await this.notifyOwner('', previous)
    if (old) await old.task
    return { ok: true }
  }
  async friendQr() {
    if (!this.state.enabled) throw new BridgeError('channel_disabled')
    const c = this.createClient(''), qr = await c.fetchQRCode()
    return { qrDataUrl: await this.encodeQr(qr.qrcode_img_content || qr.qrcode || ''), expiresAt: this.now() + 300000, note: 'iLink exposes a bot binding QR code; no separate friend-card QR API exists.' }
  }
}
