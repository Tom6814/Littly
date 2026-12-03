import test from 'node:test'
import assert from 'node:assert/strict'
import { CallSession } from './session.mjs'
const deferred=()=>{let resolve;const promise=new Promise(r=>{resolve=r});return {promise,resolve}}
const tick=()=>new Promise(r=>setImmediate(r))
test('hangup aborts inference and rejects late reply before paid TTS',async()=>{
 const pending=deferred(), events=[];let signal,speech=0,ends=0
 const s=new CallSession({send:e=>events.push(e),turn:(_,sig)=>{signal=sig;return pending.promise},speak:async()=>{speech++},finish:async()=>{ends++}})
 s.enqueue('hello');await s.end();pending.resolve({reply:'late'});await tick()
 assert.equal(signal.aborted,true);assert.equal(speech,0);assert.equal(ends,1);assert.equal(events.some(e=>e.type==='ai_text'),false)
 await s.end();assert.equal(ends,1)
})
test('interrupt thinking aborts old turn and preserves queued speech',async()=>{
 const pending=deferred(),events=[],turns=[];let speech=0
 const s=new CallSession({send:e=>events.push(e),turn:(body)=>{turns.push(body.content);return body.content==='first'?pending.promise:Promise.resolve({reply:'second answer'})},speak:async()=>{speech++},finish:async()=>{}})
 s.enqueue('first');s.enqueue('second');s.interrupt();await tick();pending.resolve({reply:'stale'});await tick()
 assert.deepEqual(turns,['first','second']);assert.equal(speech,1);assert.deepEqual(events.filter(e=>e.type==='ai_text').map(e=>e.text),['second answer'])
})
test('AI farewell ends call after speech and reports persistence errors',async()=>{
 const events=[]
 const s=new CallSession({send:e=>events.push(e),turn:async()=>({reply:'再见',end_call:true}),speak:async()=>{},finish:async()=>{throw Error('private diagnostic')}})
 s.enqueue('再见');await tick()
 assert.equal(s.ended,true);assert.ok(events.findIndex(e=>e.type==='tts_chunk_end')<events.findIndex(e=>e.type==='call_end'))
 assert.equal(events.at(-1).code,'call_save_failed');assert.equal(JSON.stringify(events).includes('private diagnostic'),false)
})
