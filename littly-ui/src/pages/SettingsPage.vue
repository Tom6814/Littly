<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { CheckCircle2, Loader2, Plug, Plus, Save, Trash2, UserRound, BrainCircuit, Activity } from 'lucide-vue-next'
import { api } from '@/api/client'
import type { CardContactMethod, ChannelPluginSetting, IdentityProfile, SetupStatus, SetupTestReport } from '@/api/types'
import CardSettingsEditor from '@/components/CardSettingsEditor.vue'

type Section = 'card' | 'channels' | 'model' | 'runtime'
const route = useRoute()
const router = useRouter()
const section = computed<Section>(() => {
  const value = String(route.query.section || 'card')
  return ['card', 'channels', 'model', 'runtime'].includes(value) ? value as Section : 'card'
})

const loading = ref(true)
const errorMsg = ref('')
const noticeMsg = ref('')
const profile = ref<IdentityProfile | null>(null)
const setup = ref<SetupStatus | null>(null)
const plugins = ref<ChannelPluginSetting[]>([])
const projectedChannels = ref<Set<string>>(new Set())
const cardContacts = ref<CardContactMethod[]>([])
const savingProfile = ref(false)
const savingChannels = ref(false)
const savingModel = ref(false)
const testingModel = ref(false)
const testReport = ref<SetupTestReport | null>(null)
const modelApiKey = ref('')
const clearMainKey = ref(false)
const enableGrowthModel = ref(false)
const growthFormat = ref('openai')
const growthBaseUrl = ref('')
const growthModelId = ref('')
const growthApiKey = ref('')
const clearGrowthKey = ref(false)

const sections = [
  { id: 'card' as Section, label: '名片', icon: UserRound },
  { id: 'channels' as Section, label: '消息渠道', icon: Plug },
  { id: 'model' as Section, label: '模型', icon: BrainCircuit },
  { id: 'runtime' as Section, label: '运行', icon: Activity },
]

function rememberProjectedContacts(contacts: CardContactMethod[]) {
  cardContacts.value = contacts || []
  projectedChannels.value = new Set((contacts || [])
    .filter((contact) => contact.id.startsWith('channel-'))
    .map((contact) => contact.channel))
}

async function refreshProjectedContacts() {
  rememberProjectedContacts((await api.cardSettings()).contacts || [])
}

function pluginHasCardProjection(plugin: ChannelPluginSetting) {
  const account = plugin.card_contact?.account?.trim() || ''
  const qrText = plugin.card_contact?.qr_text?.trim() || ''
  return plugin.channels.some((rawChannel) => {
    const channel = rawChannel.trim().toLowerCase()
    if (projectedChannels.value.has(channel)) return true
    return Boolean((account || qrText) && cardContacts.value.some((contact) =>
      contact.channel === channel && !contact.id.startsWith('channel-') &&
      (contact.account || '') === account && (contact.qr_text || '') === qrText,
    ))
  })
}

function go(next: Section) {
  router.replace({ path: '/space/settings', query: { section: next } })
  if (next === 'channels') void refreshProjectedContacts().catch(() => {})
}

async function load() {
  loading.value = true
  errorMsg.value = ''
  try {
    const [loadedProfile, loadedSetup, loadedPlugins, loadedCard] = await Promise.all([
      api.getIdentityProfile(), api.setupStatus(), api.channelPluginSettings(), api.cardSettings(),
    ])
    profile.value = loadedProfile
    setup.value = loadedSetup
    rememberProjectedContacts(loadedCard.contacts || [])
    plugins.value = loadedPlugins.map((plugin) => ({
      ...plugin,
      channels: plugin.channels?.length ? plugin.channels : [''],
      capabilities: plugin.capabilities || { text: true },
      card_contact: plugin.card_contact || { account: '', qr_text: '', visible: false },
    }))
    testReport.value = loadedSetup.last_test || null
    if (loadedSetup.verification_stale) {
      noticeMsg.value = '模型配置有改动，需要重新检查一次，确认她真的能说话。'
    }
    clearMainKey.value = false
    enableGrowthModel.value = Boolean(loadedSetup.growth_model?.model)
    growthFormat.value = loadedSetup.growth_model?.format || loadedSetup.main_model.format || 'openai'
    growthBaseUrl.value = loadedSetup.growth_model?.base_url || ''
    growthModelId.value = loadedSetup.growth_model?.model || ''
    growthApiKey.value = ''
    clearGrowthKey.value = false
  } catch (e) {
    errorMsg.value = e instanceof Error ? e.message : '设置读取失败'
  } finally {
    loading.value = false
  }
}

async function saveProfile() {
  if (!profile.value || savingProfile.value) return
  savingProfile.value = true
  errorMsg.value = ''
  noticeMsg.value = ''
  try {
    profile.value = await api.saveIdentityProfile({
      name: profile.value.name.trim(), nickname: profile.value.nickname?.trim() || '', birth_date: profile.value.birth_date || '',
    })
    noticeMsg.value = '她的名字和生日已经记下了。'
  } catch (e) {
    errorMsg.value = e instanceof Error ? e.message : '基本身份保存失败'
  } finally {
    savingProfile.value = false
  }
}

function keyStateText(model?: { has_api_key: boolean; api_key_source?: string; api_key_masked?: string } | null): string {
  if (!model?.has_api_key) return '还没有保存密钥。'
  if (model.api_key_source === 'saved') return `已有保存的密钥（${model.api_key_masked}）。`
  return '运行环境里已经有可用密钥，但没有在这里另存。'
}

function channelLabel(channel: string) {
  if (channel === 'wechat') return '微信'
  if (channel === 'qq') return 'QQ'
  return channel || '渠道'
}

function pluginFor(channel: string) {
  return plugins.value.find((plugin) => plugin.channels.includes(channel))
}

function preset(channel: 'wechat' | 'qq') {
  const existing = pluginFor(channel)
  if (existing) return
  plugins.value.push({
    name: channel === 'wechat' ? 'wechat-openilink' : 'qq-onebot',
    display_name: channelLabel(channel),
    channels: [channel],
    url: channel === 'wechat' ? 'http://127.0.0.1:18210/deliver' : 'http://127.0.0.1:18211/deliver',
    disabled: false,
    timeout_seconds: 10,
    capabilities: { text: true, reply: true, group: true },
    card_contact: { account: '', qr_text: '', visible: false },
    secret: crypto.randomUUID(),
  })
}

function addCustomPlugin() {
  plugins.value.push({
    name: '', display_name: '', channels: [''], url: '', disabled: false, timeout_seconds: 10,
    capabilities: { text: true }, card_contact: { account: '', qr_text: '', visible: false }, secret: crypto.randomUUID(),
  })
}

function removePlugin(index: number) {
  plugins.value.splice(index, 1)
}

async function saveChannels() {
  if (savingChannels.value) return
  savingChannels.value = true
  errorMsg.value = ''
  noticeMsg.value = ''
  try {
    plugins.value = (await api.saveChannelPluginSettings(plugins.value.map((plugin) => ({
      ...plugin,
      channels: plugin.channels.map((channel) => channel.trim().toLowerCase()).filter(Boolean),
      card_contact: plugin.card_contact ? {
        account: plugin.card_contact.account?.trim() || '',
        qr_text: plugin.card_contact.qr_text?.trim() || '',
        visible: Boolean(plugin.card_contact.visible),
      } : null,
    })))).map((plugin) => ({
      ...plugin,
      channels: plugin.channels?.length ? plugin.channels : [''],
      capabilities: plugin.capabilities || { text: true },
      card_contact: plugin.card_contact || { account: '', qr_text: '', visible: false },
    }))
    await refreshProjectedContacts()
    noticeMsg.value = '这些地方已经记下了。'
  } catch (e) {
    errorMsg.value = e instanceof Error ? e.message : '消息渠道保存失败'
  } finally {
    savingChannels.value = false
  }
}

async function saveModel(testAfterSave = false) {
  if (!setup.value || savingModel.value) return
  errorMsg.value = ''
  if (clearMainKey.value && modelApiKey.value.trim()) {
    errorMsg.value = '删除密钥和更换密钥不能同时进行。'
    return
  }
  if (clearGrowthKey.value && growthApiKey.value.trim()) {
    errorMsg.value = '删除 Growth 密钥和更换 Growth 密钥不能同时进行。'
    return
  }
  if (enableGrowthModel.value && !growthModelId.value.trim()) {
    errorMsg.value = '要使用独立的 Growth 模型，请填写它的模型名称；不想用就关掉这个选项。'
    return
  }
  savingModel.value = true
  errorMsg.value = ''
  noticeMsg.value = ''
  try {
    const saved = await api.saveSetupConfig({
      main_model: {
        format: setup.value.main_model.format,
        base_url: setup.value.main_model.base_url,
        model: setup.value.main_model.model,
        api_key: modelApiKey.value.trim() || undefined,
        thinking: setup.value.main_model.thinking,
        reasoning_effort: setup.value.main_model.reasoning_effort,
        stream: setup.value.main_model.stream,
        timeout_seconds: setup.value.main_model.timeout_seconds,
        clear_api_key: clearMainKey.value,
      },
      growth_model: {
        enabled: enableGrowthModel.value,
        format: growthFormat.value,
        base_url: growthBaseUrl.value.trim(),
        model: growthModelId.value.trim(),
        api_key: growthApiKey.value.trim() || undefined,
        clear_api_key: clearGrowthKey.value,
      },
    })
    modelApiKey.value = ''
    growthApiKey.value = ''
    clearMainKey.value = false
    clearGrowthKey.value = false
    setup.value = saved
    testReport.value = saved.last_test || null
    noticeMsg.value = saved.verification_stale
      ? '模型配置有改动，需要重新检查一次，确认她真的能说话。'
      : '模型连接已经记下。'
    if (testAfterSave) await testModel()
  } catch (e) {
    errorMsg.value = e instanceof Error ? e.message : '模型保存失败'
  } finally {
    savingModel.value = false
  }
}

async function testModel() {
  if (testingModel.value) return
  testingModel.value = true
  errorMsg.value = ''
  try {
    testReport.value = await api.testSetupConnection(false)
    // The server is the authority on whether this report matches the current
    // config version, but the test does not save the form. Keep unsaved main
    // model edits instead of replacing the draft with persisted values.
    const draftMainModel = setup.value?.main_model
    const fresh = await api.setupStatus()
    setup.value = draftMainModel ? { ...fresh, main_model: draftMainModel } : fresh
    noticeMsg.value = testReport.value.ok ? '这条连接是通的。' : '这条连接暂时还走不通。'
  } catch (e) {
    errorMsg.value = e instanceof Error ? e.message : '连接检查失败'
  } finally {
    testingModel.value = false
  }
}

onMounted(load)
</script>

<template>
  <div class="settings-page">
    <header class="settings-head">
      <div>
        <h1>设置</h1>
        <p>照顾她能被找到、能说话、能好好生活的那些部分。</p>
      </div>
    </header>

    <div v-if="loading" class="loading"><Loader2 :size="18" class="spin" />正在读取设置…</div>
    <div v-else class="settings-layout">
      <nav class="settings-nav" aria-label="设置分类">
        <button v-for="item in sections" :key="item.id" type="button" :class="{ active: section === item.id }" @click="go(item.id)">
          <component :is="item.icon" :size="17" />
          {{ item.label }}
        </button>
      </nav>

      <main class="settings-panel">
        <p v-if="errorMsg" class="message error">{{ errorMsg }}</p>
        <p v-if="noticeMsg" class="message ok"><CheckCircle2 :size="15" />{{ noticeMsg }}</p>

        <section v-if="section === 'card'" class="panel-section">
          <div class="section-title">
            <h2>别人遇见她时看到的样子</h2>
            <button type="button" class="primary" :disabled="savingProfile" @click="saveProfile">
              <Loader2 v-if="savingProfile" :size="15" class="spin" /><Save v-else :size="15" />记下身份
            </button>
          </div>
          <div v-if="profile" class="identity-grid">
            <label><span>名字</span><input v-model="profile.name" type="text" /></label>
            <label><span>昵称</span><input v-model="profile.nickname" type="text" /></label>
            <label><span>生日</span><input v-model="profile.birth_date" type="date" /></label>
          </div>
          <CardSettingsEditor @error="errorMsg = $event" @saved="noticeMsg = '名片已经更新。'" />
        </section>

        <section v-else-if="section === 'channels'" class="panel-section">
          <div class="section-title">
            <div>
              <h2>她能出现的地方</h2>
              <p>微信、QQ 或别的消息地方接上以后，她就能在那里遇见人。要不要写进名片，由你决定。</p>
            </div>
            <button type="button" class="primary" :disabled="savingChannels" @click="saveChannels">
              <Loader2 v-if="savingChannels" :size="15" class="spin" /><Save v-else :size="15" />记下这些地方
            </button>
          </div>

          <div class="channel-presets">
            <button type="button" :disabled="Boolean(pluginFor('wechat'))" @click="preset('wechat')"><Plus :size="14" />微信</button>
            <button type="button" :disabled="Boolean(pluginFor('qq'))" @click="preset('qq')"><Plus :size="14" />QQ</button>
            <button type="button" @click="addCustomPlugin"><Plus :size="14" />其他</button>
          </div>

          <p v-if="plugins.length === 0" class="empty">现在还没有接上别的地方。</p>
          <article v-for="(plugin, index) in plugins" :key="index" class="channel-card">
            <div class="channel-head">
              <strong>{{ plugin.display_name || channelLabel(plugin.channels[0] || '') || '新渠道' }}</strong>
              <label class="switch"><input v-model="plugin.disabled" type="checkbox" />停用</label>
              <button type="button" class="icon-button" aria-label="删除渠道" @click="removePlugin(index)"><Trash2 :size="15" /></button>
            </div>
            <div class="channel-grid">
              <label><span>显示名字</span><input v-model="plugin.display_name" type="text" placeholder="微信" /></label>
              <label><span>渠道</span><input v-model="plugin.channels[0]" type="text" placeholder="wechat" /></label>
              <label><span>连接地址</span><input v-model="plugin.url" type="url" placeholder="http://127.0.0.1:18210/deliver" /></label>
              <label><span>连接密钥</span><input v-model="plugin.secret" type="password" :placeholder="plugin.secret_set ? '已保存' : '和连接器约定好的密钥'" /></label>
              <label><span>她的账号</span><input v-model="plugin.card_contact!.account" type="text" placeholder="她在那里的账号" /></label>
              <label><span>二维码里写什么</span><input v-model="plugin.card_contact!.qr_text" type="text" placeholder="可选" /></label>
            </div>
            <label v-if="pluginHasCardProjection(plugin)" class="show-card muted">联系方式已写入名片；是否展示在“名片”里调整。</label>
            <label v-else class="show-card"><input v-model="plugin.card_contact!.visible" type="checkbox" />写入名片时先显示这个联系方式</label>
          </article>
        </section>

        <section v-else-if="section === 'model'" class="panel-section">
          <div class="section-title">
            <h2>她用来思考和说话的连接</h2>
            <div class="actions">
              <button type="button" :disabled="testingModel" @click="testModel"><Loader2 v-if="testingModel" :size="15" class="spin" />试试连接</button>
              <button type="button" class="primary" :disabled="savingModel" @click="saveModel(false)"><Save :size="15" />保存</button>
            </div>
          </div>
          <div v-if="setup" class="model-stack">
            <section class="model-card">
              <h3>主模型</h3>
              <div class="model-grid">
                <label><span>接口格式</span><select v-model="setup.main_model.format"><option v-for="provider in setup.providers" :key="provider.format" :value="provider.format">{{ provider.label }}</option></select></label>
                <label><span>接口地址</span><input v-model="setup.main_model.base_url" type="url" /></label>
                <label><span>模型</span><input v-model="setup.main_model.model" type="text" /></label>
                <label><span>API Key</span><input v-model="modelApiKey" type="password" autocomplete="off" :placeholder="setup.main_model.has_api_key ? '已保存，输入可更换' : '填写 API Key'" /></label>
              </div>
              <div class="key-row">
                <span>{{ keyStateText(setup.main_model) }}</span>
                <label v-if="setup.main_model.api_key_source === 'saved'" class="inline-check"><input v-model="clearMainKey" type="checkbox" />删除已保存密钥</label>
              </div>
            </section>

            <section class="model-card">
              <label class="inline-check growth-toggle"><input v-model="enableGrowthModel" type="checkbox" />让她在后台整理和成长时使用另一个模型</label>
              <div v-if="enableGrowthModel" class="model-grid growth-grid">
                <label><span>接口格式</span><select v-model="growthFormat"><option v-for="provider in setup.providers" :key="provider.format" :value="provider.format">{{ provider.label }}</option></select></label>
                <label><span>接口地址</span><input v-model="growthBaseUrl" type="url" /></label>
                <label><span>Growth 模型</span><input v-model="growthModelId" type="text" /></label>
                <label><span>Growth API Key</span><input v-model="growthApiKey" type="password" autocomplete="off" :placeholder="setup.growth_model?.has_api_key ? '已保存，输入可更换' : '不需要独立密钥时留空'" /></label>
              </div>
              <div v-if="enableGrowthModel" class="key-row">
                <span v-if="setup.growth_model?.has_api_key">{{ keyStateText(setup.growth_model) }}</span>
                <span v-else>Growth 暂未保存独立密钥。</span>
                <label v-if="setup.growth_model?.api_key_source === 'saved'" class="inline-check"><input v-model="clearGrowthKey" type="checkbox" />删除 Growth 密钥</label>
              </div>
            </section>
          </div>
          <div v-if="testReport" class="test-report" :class="{ failed: !testReport.ok }">
            <strong>{{ testReport.summary }}</strong>
            <ul v-if="testReport.checks?.length">
              <li v-for="check in testReport.checks" :key="check.id">{{ check.label }}：{{ check.detail }}</li>
            </ul>
          </div>
        </section>

        <section v-else class="panel-section">
          <div class="section-title"><h2>她今天怎样运行</h2></div>
          <div class="runtime-links">
            <RouterLink to="/observatory">她此刻的运行</RouterLink>
            <RouterLink to="/observatory/traces">她刚刚怎样想</RouterLink>
            <RouterLink to="/observatory/boundary">边界与记录</RouterLink>
            <RouterLink to="/observatory/intake">她读过和写下的东西</RouterLink>
          </div>
        </section>
      </main>
    </div>
  </div>
</template>

<style scoped>
.settings-page { max-width: 1120px; margin: 0 auto; padding: 34px 28px 56px; }
.settings-head h1 { margin: 0; font-size: 30px; letter-spacing: -0.03em; }
.settings-head p, .section-title p { margin: 7px 0 0; color: var(--md-on-surface-variant); font-size: var(--text-sm); }
.loading { min-height: 45vh; display: flex; align-items: center; justify-content: center; gap: 8px; color: var(--md-on-surface-variant); }
.settings-layout { display: grid; grid-template-columns: 190px minmax(0, 1fr); gap: 24px; margin-top: 28px; }
.settings-nav { display: flex; flex-direction: column; gap: 6px; position: sticky; top: 24px; align-self: start; }
.settings-nav button { height: 42px; border: 0; border-radius: 14px; background: transparent; color: var(--md-on-surface-variant); display: flex; align-items: center; gap: 10px; padding: 0 13px; font-weight: 650; cursor: pointer; }
.settings-nav button.active { background: var(--md-secondary-container); color: var(--md-on-secondary-container); }
.settings-panel { min-width: 0; }
.panel-section { background: var(--md-surface-low); border: 1px solid var(--md-outline-variant); border-radius: 24px; padding: 24px; display: grid; gap: 22px; }
.section-title { display: flex; justify-content: space-between; align-items: flex-start; gap: 14px; }
.section-title h2 { margin: 0; font-size: 22px; letter-spacing: -0.02em; }
.identity-grid, .channel-grid, .model-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 14px; }
label span { display: block; margin: 0 0 6px 3px; color: var(--md-on-surface-variant); font-size: 12px; font-weight: 650; }
input, select { width: 100%; box-sizing: border-box; height: 42px; border: 1px solid var(--md-outline-variant); border-radius: 13px; background: var(--md-surface); color: var(--md-on-surface); padding: 0 12px; font: inherit; }
button, .runtime-links a { border: 1px solid var(--md-outline-variant); border-radius: 999px; background: var(--md-surface); color: var(--md-on-surface); min-height: 36px; padding: 0 14px; display: inline-flex; align-items: center; justify-content: center; gap: 6px; font: inherit; font-size: var(--text-sm); font-weight: 650; cursor: pointer; text-decoration: none; }
button.primary { border-color: var(--md-primary); background: var(--md-primary); color: var(--md-on-primary); }
button:disabled { opacity: .45; cursor: default; }
.channel-presets { display: flex; flex-wrap: wrap; gap: 9px; }
.channel-card { border: 1px solid var(--md-outline-variant); border-radius: 18px; background: var(--md-surface); padding: 16px; display: grid; gap: 14px; margin-bottom: 14px; }
.channel-head { display: flex; align-items: center; gap: 12px; }
.channel-head strong { flex: 1; font-size: 17px; }
.switch, .show-card { display: flex; align-items: center; gap: 7px; color: var(--md-on-surface-variant); font-size: var(--text-sm); }
.switch input, .show-card input { width: auto; height: auto; }
.icon-button { width: 34px; padding: 0; }
.empty { color: var(--md-on-surface-variant); }
.message { margin: 0 0 14px; display: flex; align-items: center; gap: 6px; font-size: var(--text-sm); }
.message.error { color: var(--md-error); }
.message.ok { color: var(--md-primary); }
.actions { display: flex; gap: 8px; }
.model-stack { display: grid; gap: 16px; }
.model-card { border: 1px solid var(--md-outline-variant); border-radius: 18px; background: var(--md-surface); padding: 16px; display: grid; gap: 13px; }
.model-card h3 { margin: 0; font-size: 17px; }
.key-row { display: flex; flex-wrap: wrap; align-items: center; gap: 10px 16px; color: var(--md-on-surface-variant); font-size: var(--text-sm); }
.inline-check { display: inline-flex; align-items: center; gap: 7px; font-size: var(--text-sm); color: var(--md-on-surface-variant); }
.inline-check input { width: auto; height: auto; }
.growth-toggle { color: var(--md-on-surface); font-weight: 650; }
.test-report { border-radius: 14px; padding: 12px 14px; background: var(--md-secondary-container); color: var(--md-on-secondary-container); }
.test-report ul { margin: 8px 0 0; padding-left: 18px; }
.test-report.failed { background: var(--md-error-container); color: var(--md-on-error-container); }
.runtime-links { display: flex; flex-wrap: wrap; gap: 10px; }
.spin { animation: spin 1s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
@media (max-width: 760px) {
  .settings-page { padding: 22px 16px 80px; }
  .settings-layout { grid-template-columns: 1fr; }
  .settings-nav { position: static; flex-direction: row; overflow-x: auto; }
  .settings-nav button { flex-shrink: 0; }
  .identity-grid, .channel-grid, .model-grid { grid-template-columns: 1fr; }
}
</style>
