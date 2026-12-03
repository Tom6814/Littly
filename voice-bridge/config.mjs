export function mergeVoiceConfig(saved = {}, env = {}) {
 const read = (key, fallback) => Object.hasOwn(saved, key) ? saved[key] : fallback
 return {
  deepgram_api_key: read('deepgram_api_key', env.DEEPGRAM_API_KEY || ''),
  fish_api_key: read('fish_api_key', env.FISH_AUDIO_API_KEY || ''),
  model: read('model', env.FISH_AUDIO_MODEL || 's2.1-pro-free'),
  reference_id: read('reference_id', env.FISH_AUDIO_REFERENCE_ID || ''),
  speed: Math.max(0.5, Math.min(2, Number(read('speed', 1)) || 1)),
  temperature: Math.max(0, Math.min(1, Number(read('temperature', 0.7)))),
 }
}
export async function loadVoiceConfig(core, token, signal, fetchImpl = fetch, env = process.env) {
 const res = await fetchImpl(core + '/littly/api/call/config', { signal, redirect: 'error', headers: { 'X-Littly-Bridge-Token': token } })
 if (!res.ok) throw new Error('voice_config_unavailable')
 return mergeVoiceConfig(await res.json(), env)
}
