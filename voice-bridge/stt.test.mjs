import test from 'node:test'
import assert from 'node:assert/strict'
import { EventEmitter } from 'node:events'
import { DeepgramSTT } from './stt.mjs'
class Socket extends EventEmitter {
 static OPEN=1
 constructor(){super();this.readyState=0;this.sent=[];Socket.instances.push(this)}
 send(data){this.sent.push(data)} close(){this.readyState=3} terminate(){this.readyState=3}
 static instances=[]
}
test('ready waits for upstream and queued first PCM flushes in order',()=>{
 let ready=0; const stt=new DeepgramSTT('test',{onReady:()=>ready++},Socket)
 stt.connect();stt.sendPCM(Buffer.from([1,2]));stt.sendPCM(Buffer.from([3,4]));assert.equal(ready,0)
 const ws=stt.ws;ws.readyState=1;ws.emit('open');assert.equal(ready,1)
 assert.deepEqual(ws.sent,[Buffer.from([1,2]),Buffer.from([3,4])]);stt.close()
})
test('close during handshake discards buffers and late open cannot signal ready',()=>{
 let ready=0;const stt=new DeepgramSTT('test',{onReady:()=>ready++},Socket)
 stt.connect();const ws=stt.ws;stt.sendPCM(Buffer.alloc(4));stt.close();ws.readyState=1;ws.emit('open')
 assert.equal(ready,0);assert.equal(stt.pcmBytes,0);assert.equal(ws.sent.length,0)
})
test('reconnect audio backlog is bounded and surfaces overflow',()=>{
 let errors=0;const stt=new DeepgramSTT('test',{onError:()=>errors++},Socket)
 stt.connect();stt.sendPCM(Buffer.alloc(160000));stt.sendPCM(Buffer.alloc(2));assert.equal(stt.pcmBytes,160000);assert.equal(errors,1);stt.close()
})
