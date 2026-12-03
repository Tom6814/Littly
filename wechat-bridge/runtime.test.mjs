import test from 'node:test'
import assert from 'node:assert/strict'
import { WechatRuntime } from './runtime.mjs'
const deferred = () => { let resolve; const promise = new Promise(r => { resolve = r }); return { promise, resolve } }
function fixture(state = {}) {
 const clients = [], logins = [], bindings = [], inbound = deferred(); let now = 1000000
 const rt = new WechatRuntime({ state, now: () => now, encodeQr: async s => 'data:'+s, extractText: m => m.text,
  inbound: () => inbound.promise, onBound: async body => { bindings.push(body) },
  createClient: () => { const done = deferred(), login = deferred(); logins.push(login)
   const c = { setContextToken(){}, push: async () => { c.sent++; return 'receipt' }, sent:0,
    loginWithQr: callbacks => { queueMicrotask(() => callbacks.on_qrcode('qr')); return login.promise },
    monitor: (handler, opts) => { c.handler=handler;c.opts=opts;opts.on_response();return done.promise }, done }
   clients.push(c);return c
  },
 })
 return { rt,clients,logins,bindings,inbound, advance: n => {now += n} }
}
test('logout and explicit cancellation fence delayed QR confirmation',async()=>{
 for (const logout of [true,false]) {
  const f=fixture(); const bind=await f.rt.startBind()
  if(logout) await f.rt.logout();else f.rt.cancel(bind.sessionId)
  f.logins[0].resolve({connected:true,bot_token:'late',bot_id:'old'})
  await f.rt.sessions.get(bind.sessionId).task
  assert.equal(f.rt.status().bound,false);assert.equal(f.rt.monitor,null)
 }
})
test('replacement login starts new client; late old callback cannot change cursor or send',async()=>{
 const f=fixture({botToken:'old',contexts:{alice:{token:'ctx',lastInboundAt:1000000}},cursor:'saved'})
 f.rt.startMonitor();const old=f.clients[0];assert.equal(old.opts.initial_buf,'saved')
 const pending=old.handler({from_user_id:'alice',context_token:'ctx',text:'hello'})
 const bind=await f.rt.startBind();f.logins[1].resolve({connected:true,bot_token:'new',bot_id:'new'});await f.rt.sessions.get(bind.sessionId).task
 const current=f.rt.monitor;old.opts.on_buf_update('stale');old.opts.on_error();f.inbound.resolve('late reply');await pending
 assert.equal(old.sent,0);assert.equal(f.rt.state.cursor,'');assert.equal(f.rt.monitor,current);assert.equal(f.rt.phase,'connected')
 current.client.opts.on_buf_update('new-cursor');assert.equal(f.rt.state.cursor,'new-cursor')
})
test('window timestamps, legacy contexts, disabled channel and genuine receipts',async()=>{
 const f=fixture({botToken:'token',contexts:{legacy:'old-token',alice:{token:'ctx',lastInboundAt:1000000}}});f.rt.startMonitor()
 assert.equal(f.rt.status('alice').windowFresh,true)
 assert.deepEqual(await f.rt.push('alice','hello'),{ok:true,clientId:'receipt'})
 await assert.rejects(f.rt.push('legacy','hello'),/window_expired/)
 f.advance(86400000);assert.equal(f.rt.status('alice').windowFresh,false);await assert.rejects(f.rt.push('alice','hello'),/window_expired/)
 f.rt.setEnabled(false);await assert.rejects(f.rt.push('alice','hello'),/channel_disabled/)
 assert.equal(f.rt.status().status,'stopped')
})

test('confirmed rebind synchronizes owner only after cancelling previous identity',async()=>{
 const f=fixture({botToken:'old',userId:'old-owner'})
 const bind=await f.rt.startBind();f.logins[0].resolve({connected:true,bot_token:'new',bot_id:'new',user_id:'new-owner'})
 await f.rt.sessions.get(bind.sessionId).task
 assert.deepEqual(f.bindings,[{channel:'wechat',owner_external_id:'',previous_external_id:'old-owner'},{channel:'wechat',owner_external_id:'new-owner',previous_external_id:'old-owner'}])
 // Finish the mocked SDK monitor when its abort arrives.
 const handle=f.rt.monitor;handle.abort.signal.addEventListener('abort',()=>handle.client.done.resolve())
 await f.rt.logout()
 assert.deepEqual(f.bindings.at(-1),{channel:'wechat',owner_external_id:'',previous_external_id:'new-owner'})
})
test('logout sync failure is surfaced and repeated logout retries previous account',async()=>{
 const f=fixture({userId:'owner',botToken:'token'});let attempts=0
 f.rt.onBound=async body=>{attempts++;assert.equal(body.previous_external_id,'owner');if(attempts===1)throw Error('offline')}
 await assert.rejects(f.rt.logout(),/offline/);assert.equal(f.rt.status().bound,false)
 await f.rt.logout();assert.equal(attempts,2);assert.equal(f.rt.state.pendingOwnerSync,null)
})
