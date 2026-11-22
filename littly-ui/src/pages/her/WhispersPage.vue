<script setup lang="ts">
/**
 * 碎碎念页 —— 她只给自己的零散念头。
 *
 * 真相在后端 `vault/whispers/WHISPERS.md`；这个页面按写入顺序倒序读取，
 * 支持搜索/翻旧和明确删除。删除只移除碎念，不动长期记忆。
 */
import { onMounted, ref } from 'vue'
import {
  Badge,
  Button,
  CalloutBanner,
  ConfirmDeleteDialog,
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
  InlineLoadingRow,
  Input,
  PageShell,
  SettingsRow,
  SettingsSection,
  toast,
} from '@felinic/ui'
import { Search, Trash2 } from 'lucide-vue-next'
import { errText } from './shared/format'
import { whisperApi, type WhisperEntry } from './api'

const entries = ref<WhisperEntry[]>([])
const loading = ref(false)
const loadingMore = ref(false)
const loadError = ref('')
const hasMore = ref(false)
const nextBefore = ref(0)
const query = ref('')
const appliedQuery = ref('')
const warnings = ref<string[]>([])
const path = ref('')

const deleteTarget = ref<WhisperEntry | null>(null)
const deleting = ref(false)

function exactTime(entry: WhisperEntry): string {
  const raw = entry.at_text || entry.at
  const parsed = new Date(raw)
  if (Number.isNaN(parsed.getTime())) return raw || '—'
  return parsed.toLocaleString('zh-CN', {
    year: 'numeric', month: '2-digit', day: '2-digit',
    hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false,
  })
}

async function load(): Promise<void> {
  loading.value = true
  loadError.value = ''
  appliedQuery.value = query.value.trim()
  try {
    const out = await whisperApi.list({ limit: 30, q: appliedQuery.value || undefined })
    entries.value = out.entries
    hasMore.value = out.hasMore
    nextBefore.value = out.nextBefore
    warnings.value = out.warnings
    path.value = out.path
  } catch (e) {
    entries.value = []
    hasMore.value = false
    loadError.value = errText(e)
  } finally {
    loading.value = false
  }
}

async function loadMore(): Promise<void> {
  if (!hasMore.value || loadingMore.value) return
  loadingMore.value = true
  try {
    const out = await whisperApi.list({
      limit: 30,
      before: nextBefore.value,
      q: appliedQuery.value || undefined,
    })
    entries.value = [...entries.value, ...out.entries]
    hasMore.value = out.hasMore
    nextBefore.value = out.nextBefore
    warnings.value = out.warnings
  } catch (e) {
    toast.error(errText(e))
  } finally {
    loadingMore.value = false
  }
}

function clearSearch(): void {
  query.value = ''
  void load()
}

async function confirmDelete(): Promise<void> {
  const target = deleteTarget.value
  if (!target) return
  deleting.value = true
  try {
    await whisperApi.remove(target.id)
    deleteTarget.value = null
    entries.value = entries.value.filter((e) => e.id !== target.id)
    toast.success('这条碎碎念已删除')
  } catch (e) {
    toast.error(errText(e))
  } finally {
    deleting.value = false
  }
}

onMounted(() => void load())
</script>

<template>
  <PageShell
    title="碎碎念"
    description="她只给自己的零散念头：短、口语、不完整都可以。不是事实、日记或长期记忆，也不会自动发给谁。"
  >
    <template #actions>
      <div class="flex items-center gap-2">
        <Input
          v-model="query"
          class="w-56"
          placeholder="搜索碎碎念正文"
          @keyup.enter="load"
        />
        <Button
          variant="outline"
          @click="load"
        >
          <Search />
          搜索
        </Button>
        <Button
          v-if="appliedQuery"
          variant="ghost"
          @click="clearSearch"
        >
          清除
        </Button>
      </div>
    </template>

    <CalloutBanner
      v-if="loadError"
      tone="destructive"
      title="碎碎念加载失败"
      :description="loadError"
    >
      <Button
        variant="outline"
        size="sm"
        @click="load"
      >
        重试
      </Button>
    </CalloutBanner>

    <CalloutBanner
      v-else-if="warnings.length > 0"
      tone="warning"
      title="日志提示"
      :description="warnings.join('；')"
    />

    <InlineLoadingRow
      v-if="loading && entries.length === 0"
      surface="tab"
      size="md"
    >
      正在读取碎碎念…
    </InlineLoadingRow>

    <Empty v-else-if="!loading && entries.length === 0">
      <EmptyHeader>
        <EmptyTitle>{{ appliedQuery ? '没有搜到' : '还没有碎碎念' }}</EmptyTitle>
        <EmptyDescription>
          {{ appliedQuery ? '换一个词试试，或清除搜索。' : '她还没有写下只给自己的念头。有念头时才会写，不必每轮都有。' }}
        </EmptyDescription>
      </EmptyHeader>
      <Button
        v-if="appliedQuery"
        variant="outline"
        @click="clearSearch"
      >
        清除搜索
      </Button>
    </Empty>

    <SettingsSection
      v-else
      :title="appliedQuery ? `搜索结果 · ${entries.length}` : '按时间倒序'"
    >
      <template #actions>
        <span
          v-if="path"
          class="max-w-[28rem] truncate text-caption text-muted-foreground"
          :title="path"
        >{{ path }}</span>
      </template>

      <SettingsRow
        v-for="(entry, index) in entries"
        :key="entry.id"
        align="start"
        :divider="index < entries.length - 1"
      >
        <template #content>
          <div class="min-w-0 space-y-2">
            <div class="flex flex-wrap items-center gap-1.5">
              <span class="text-caption text-muted-foreground">{{ exactTime(entry) }}</span>
              <Badge variant="outline">{{ entry.id }}</Badge>
              <Badge
                v-for="pid in entry.people_ids"
                :key="`p-${pid}`"
                variant="secondary"
              >
                人物 {{ pid }}
              </Badge>
              <Badge
                v-for="eid in entry.event_ids"
                :key="`e-${eid}`"
                variant="secondary"
              >
                事件 {{ eid }}
              </Badge>
            </div>
            <p class="whitespace-pre-wrap text-body text-foreground">
              {{ entry.body }}
            </p>
            <p class="text-caption text-muted-foreground">
              精确时间：{{ entry.at_text || entry.at }}
            </p>
          </div>
        </template>
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label="删除这条碎碎念"
          @click="deleteTarget = entry"
        >
          <Trash2 />
        </Button>
      </SettingsRow>

      <div
        v-if="hasMore"
        class="flex justify-center px-4 py-4"
      >
        <Button
          variant="outline"
          :loading="loadingMore"
          @click="loadMore"
        >
          加载更早的碎碎念
        </Button>
      </div>
    </SettingsSection>

    <ConfirmDeleteDialog
      :open="deleteTarget !== null"
      title="删除这条碎碎念？"
      :description="deleteTarget ? deleteTarget.body.slice(0, 80) : ''"
      cancel-label="取消"
      confirm-label="删除"
      :loading="deleting"
      @update:open="(open) => { if (!open) deleteTarget = null }"
      @confirm="confirmDelete"
    />
  </PageShell>
</template>
