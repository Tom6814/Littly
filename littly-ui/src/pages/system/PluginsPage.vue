<script setup lang="ts">
/**
 * 扩展 —— 宿主自带的能力，可自行开启或停用。
 *
 * 这里没有第三方代码加载器：能装什么由程序决定，开关只决定「她用不用」。
 * 数据来自正式接口 `GET /littly/api/extensions`，不经过全局 shim。
 */
import { onMounted, ref } from 'vue'
import {
  Badge,
  Button,
  Input,
  CalloutBanner,
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
  InlineLoadingRow,
  PageShell,
  SettingsRow,
  SettingsSection,
  Switch,
  toast,
} from '@felinic/ui'
import { ApiError, request } from '@/api/client'

interface Extension {
  id: string
  version?: string
  title?: string
  description?: string
  capabilities?: string[]
  enabled?: boolean
  config?: { max_items?: number }
  failure?: string
}

const loading = ref(true)
const error = ref('')
const extensions = ref<Extension[]>([])
const networkAllowed = ref(true)
const busy = ref('')
const rssMaxItems = ref('20')

onMounted(load)

async function load(): Promise<void> {
  loading.value = true
  error.value = ''
  try {
    const data = await request<{ extensions?: Extension[]; network_allowed?: boolean }>('/littly/api/extensions')
    extensions.value = data.extensions ?? []
    rssMaxItems.value = String(extensions.value.find((e) => e.id === 'rss')?.config?.max_items ?? 20)
    networkAllowed.value = data.network_allowed !== false
  } catch (e) {
    error.value = e instanceof ApiError ? e.message : String(e)
  } finally {
    loading.value = false
  }
}

async function toggle(ext: Extension, enabled: boolean): Promise<void> {
  busy.value = ext.id
  try {
    await request(`/littly/api/extensions/${encodeURIComponent(ext.id)}`, {
      method: 'POST',
      body: { enabled },
    })
    toast(enabled ? `已启用 ${ext.title ?? ext.id}` : `已停用 ${ext.title ?? ext.id}`)
    await load()
  } catch (e) {
    error.value = e instanceof ApiError ? e.message : String(e)
  } finally {
    busy.value = ''
  }
}
async function saveRSSConfig(): Promise<void> {
  const maxItems = Number(rssMaxItems.value)
  if (!Number.isInteger(maxItems) || maxItems < 1 || maxItems > 20) {
    error.value = '每次返回条数必须是 1 到 20 的整数'
    return
  }
  busy.value = 'rss-config'
  error.value = ''
  try {
    await request('/littly/api/extensions/rss/config', { method: 'PUT', body: { max_items: maxItems } })
    toast('RSS 配置已保存')
    await load()
  } catch (e) {
    error.value = e instanceof ApiError ? e.message : String(e)
  } finally {
    busy.value = ''
  }
}
</script>

<template>
  <PageShell
    title="扩展"
    description="程序自带的能力，可以自行开启或停用。这里不加载第三方代码，也没有插件市场。"
  >
    <CalloutBanner
      v-if="error"
      tone="destructive"
      :description="`扩展操作未完成：${error}`"
      size="sm"
    />
    <CalloutBanner
      v-else-if="!networkAllowed"
      tone="warning"
      description="网络访问已关闭。RSS 扩展仍可开启，但抓取会失败——先在设置里打开网络访问。"
      size="sm"
    />

    <InlineLoadingRow v-if="loading" surface="tab" size="md">正在读取扩展…</InlineLoadingRow>

    <SettingsSection v-else title="已安装">
      <div v-if="extensions.length === 0">
        <Empty>
          <EmptyHeader>
            <EmptyTitle>没有可用的扩展</EmptyTitle>
            <EmptyDescription>这个构建没有随程序交付任何扩展。</EmptyDescription>
          </EmptyHeader>
        </Empty>
      </div>
      <SettingsRow
        v-for="ext in extensions"
        :key="ext.id"
        :label="ext.title || ext.id"
        :description="ext.description || ext.id"
        align="start"
      >
        <div class="flex flex-col items-end gap-2">
          <div class="flex items-center gap-2">
            <Badge variant="outline" size="sm">v{{ ext.version || '1' }}</Badge>
            <Badge :variant="ext.enabled ? 'secondary' : 'outline'" size="sm">
              {{ ext.enabled ? '已启用' : '已停用' }}
            </Badge>
            <Switch
              :model-value="ext.enabled ?? false"
              :disabled="Boolean(busy)"
              :aria-label="`启用 ${ext.title || ext.id}`"
              @update:model-value="(v: boolean) => toggle(ext, v)"
            />
          </div>
          <p v-if="ext.capabilities?.length" class="text-caption text-muted-foreground">
            会获得：{{ ext.capabilities.join('、') }}
          </p>
          <p v-if="ext.failure" class="text-caption text-destructive">上次失败：{{ ext.failure }}</p>
        </div>
      </SettingsRow>
    </SettingsSection>

    <SettingsSection v-if="!loading && extensions.some((e) => e.id === 'rss')" title="RSS 设置" description="保存配置不会启用扩展；开启后，下次读取开始使用新上限。">
      <SettingsRow label="每次最多返回条数" description="1 到 20 条；工具请求更多时，也只返回这里设置的数量。" stack="sm">
        <Input v-model="rssMaxItems" type="number" min="1" max="20" step="1" aria-label="RSS 每次最多返回条数" :disabled="Boolean(busy)" />
      </SettingsRow>
      <SettingsRow label="保存 RSS 设置">
        <Button variant="outline" :loading="busy === 'rss-config'" :disabled="Boolean(busy)" @click="saveRSSConfig">保存 RSS 配置</Button>
      </SettingsRow>
    </SettingsSection>

    <p class="text-caption text-muted-foreground">
      扩展只能使用预先声明的能力（例如只读抓取 RSS），不会拿到管理接口、数据库、原始私聊或任意进程权限。
      第三方扩展的加载与权限隔离还没有实现，所以这里不提供安装入口。
    </p>
  </PageShell>
</template>
