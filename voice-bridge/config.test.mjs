import test from 'node:test'
import assert from 'node:assert/strict'
import http from 'node:http'
import { once } from 'node:events'
import { loadVoiceConfig, mergeVoiceConfig } from './config.mjs'
test('saved voice settings override environment including explicitly cleared keys',()=>{
 const cfg=mergeVoiceConfig({deepgram_api_key:'saved-dg',fish_api_key:'',speed:1.5,temperature:0,model:'saved',reference_id:'voice'},{DEEPGRAM_API_KEY:'env',FISH_AUDIO_API_KEY:'env'})
 assert.equal(cfg.deepgram_api_key,'saved-dg');assert.equal(cfg.fish_api_key,'');assert.equal(cfg.speed,1.5);assert.equal(cfg.temperature,0);assert.equal(cfg.model,'saved');assert.equal(cfg.reference_id,'voice')
})
test('each call fetches authenticated current settings and propagates cancellation',async()=>{
 let requests=0
 const fake=async(url,options)=>{assert.equal(url,'http://core/littly/api/call/config');assert.equal(options.headers['X-Littly-Bridge-Token'],'token');assert.ok(options.signal);assert.equal(options.redirect,'error');return {ok:true,json:async()=>({deepgram_api_key:'revision-'+(++requests)})}}
 const ac=new AbortController()
 assert.equal((await loadVoiceConfig('http://core','token',ac.signal,fake,{})).deepgram_api_key,'revision-1')
 assert.equal((await loadVoiceConfig('http://core','token',ac.signal,fake,{})).deepgram_api_key,'revision-2')
 await assert.rejects(loadVoiceConfig('http://core','token',ac.signal,async()=>({ok:false})),/voice_config_unavailable/)
})

test('core redirect cannot forward the bridge token to another endpoint',async()=>{
 let hits=0
 const target=http.createServer((req,res)=>{hits++;res.end('{}')})
 target.listen(0,'127.0.0.1');await once(target,'listening')
 const source=http.createServer((req,res)=>{res.writeHead(302,{Location:`http://127.0.0.1:${target.address().port}/steal`});res.end()})
 source.listen(0,'127.0.0.1');await once(source,'listening')
 try{
  await assert.rejects(loadVoiceConfig(`http://127.0.0.1:${source.address().port}`,'private-token',AbortSignal.timeout(1000)))
  assert.equal(hits,0)
 }finally{await Promise.all([new Promise(r=>source.close(r)),new Promise(r=>target.close(r))])}
})
