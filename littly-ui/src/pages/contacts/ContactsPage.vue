<script setup lang="ts">
/**
 * 联系人页 —— 她认识的人、关系网与每个人的记忆速览。
 *
 * 行为基线：旧 React ContactsPage（搜索、改名、详情抽屉、关系创建、去聊天）。
 * 旧页没有「删除联系人」入口（后端 DELETE 是硬删），本版同样不暴露删除。
 * 联系人由各渠道/对话自动出现，没有「新建联系人」——这是数据模型事实，不是缺功能。
 */
import { computed, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  Avatar,
  AvatarFallback,
  Badge,
  Button,
  CalloutBanner,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogHeader,
  DialogPanel,
  DialogTitle,
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
  FieldStack,
  FormStack,
  InlineLoadingRow,
  Input,
  Switch,
  PageShell,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SettingsRow,
  SettingsSection,
  SurfaceCard,
  toast,
} from '@felinic/ui'
import { MessageCircle, Plus, UserRound } from 'lucide-vue-next'
import { errText, fmtAgo } from '@/pages/her/shared/format'
import { useBots } from '@/stores/bots'
import {
  contactsApi,
  focusApi,
  heartTraceApi,
  profileApi,
  profileConfidenceLabel,
  profileSourceLabel,
  relationsApi,
  memoryPreviewApi,
  type Contact,
  type MemoryPreview,
  type FocusPosition,
  type FocusView,
  type HeartTrace,
  type ProfileItem,
  type Relation,
} from './api'

const router = useRouter()
const bots = useBots()
const botId = computed(() => bots.currentBotId.value ?? '')

const contacts = ref<Contact[]>([])
const relations = ref<Relation[]>([])
const loading = ref(false)
const loadError = ref('')
const search = ref('')

const detail = ref<Contact | null>(null)
const detailMemories = ref<MemoryPreview[]>([])
const detailLoading = ref(false)

// 她对这个人的结构化认识：来源、置信度、时效都在，本人可以纠正。
const detailProfile = ref<ProfileItem[]>([])
const profileLoading = ref(false)
const newProfileAttribute = ref('likes')
const newProfileValue = ref('')
const savingProfile = ref(false)
// 纠正用行内输入，不用浏览器弹窗：弹窗和页面其余部分完全不是一个东西，
// 而且它会阻塞渲染，让这条路径无法被自动化验证。
const editingProfileId = ref('')
const editingProfileValue = ref('')
const focus = ref<FocusView | null>(null)
const focusBusy = ref(false)
// 她写给这个人的心迹。只属于这个人，读它不会让内容进到别人的会话。
const detailTraces = ref<HeartTrace[]>([])
const tracesLoading = ref(false)
const traceBusy = ref(false)

const PROFILE_ATTRIBUTES = [
  { value: 'nickname', label: '她怎么叫他' },
  { value: 'likes', label: '喜欢' },
  { value: 'dislikes', label: '不喜欢' },
  { value: 'food', label: '吃的' },
  { value: 'topics', label: '常聊' },
  { value: 'cadence', label: '一般什么时候在' },
  { value: 'birthday', label: '生日' },
  { value: 'timezone', label: '时区' },
  { value: 'boundaries', label: '边界' },
]

const renameTarget = ref<Contact | null>(null)
const renameText = ref('')
const saving = ref(false)

const relationOpen = ref(false)
const relationForm = ref({ fromId: '', toId: '', type: '', description: '' })
const relationSaving = ref(false)

const filtered = computed(() => {
  const q = search.value.trim().toLowerCase()
  if (!q) return contacts.value
  return contacts.value.filter(
    (c) =>
      c.name.toLowerCase().includes(q) ||
      c.brief.toLowerCase().includes(q) ||
      c.externalId.toLowerCase().includes(q),
  )
})

function relationsOf(sender: string): Relation[] {
  return relations.value.filter((r) => r.fromContactId === sender || r.toContactId === sender)
}

async function load(): Promise<void> {
  if (!botId.value) {
    contacts.value = []
    relations.value = []
    return
  }
  loading.value = true
  loadError.value = ''
  try {
    const [contactList, relationList] = await Promise.all([
      contactsApi.list(botId.value),
      relationsApi.list(botId.value),
    ])
    contacts.value = contactList
    relations.value = relationList
  } catch (e) {
    contacts.value = []
    relations.value = []
    loadError.value = errText(e)
  } finally {
    loading.value = false
  }
}

async function openDetail(contact: Contact): Promise<void> {
  detail.value = contact
  detailMemories.value = []
  detailProfile.value = []
  detailTraces.value = []
  detailLoading.value = true
  void loadProfile(contact.id)
  void loadTraces(contact.id)
  void loadFocus()
  try {
    const list = await memoryPreviewApi.list(botId.value, contact.id)
    detailMemories.value = list.filter((m) => !m.deleted).slice(0, 8)
  } catch {
    // 记忆速览是补充信息；失败不打断详情阅读（顶部有全局加载错误兜底）
  } finally {
    detailLoading.value = false
  }
}

async function loadProfile(personId: string): Promise<void> {
  if (!personId) return
  profileLoading.value = true
  try {
    detailProfile.value = await profileApi.list(personId)
  } catch {
    // 认识条目读取失败不挡住详情；下面的空态会说明当前没有可用条目
    detailProfile.value = []
  } finally {
    profileLoading.value = false
  }
}

async function loadTraces(personId: string): Promise<void> {
  if (!personId) return
  tracesLoading.value = true
  try {
    detailTraces.value = await heartTraceApi.list(personId)
  } catch {
    detailTraces.value = []
  } finally {
    tracesLoading.value = false
  }
}

async function removeTrace(trace: HeartTrace): Promise<void> {
  const target = detail.value
  if (!target) return
  traceBusy.value = true
  try {
    await heartTraceApi.remove(trace.id)
    await loadTraces(target.id)
    toast.success('已删除这条心迹')
  } catch (e) {
    toast.error(e instanceof Error ? e.message : '删除失败')
  } finally {
    traceBusy.value = false
  }
}

function fmtTraceTime(value?: string): string {
  if (!value) return ''
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return ''
  return d.toLocaleDateString()
}

async function loadFocus(): Promise<void> {
  try {
    focus.value = await focusApi.get()
  } catch {
    focus.value = null
  }
}

/** 这个人是否在三个可变重点位里（固定首选位单独展示）。 */
function focusPositionOf(personId: string): FocusPosition | null {
  return focus.value?.positions.find((p) => p.personId === personId && p.state !== 'dormant') ?? null
}

function isPrimary(personId: string): boolean {
  return focus.value?.primary.personId === personId
}

async function placeFocus(): Promise<void> {
  const target = detail.value
  if (!target) return
  focusBusy.value = true
  try {
    await focusApi.act(target.id, 'place', '手动指定')
    await loadFocus()
    toast.success(`已把 ${target.name} 放进重点关系`)
  } catch (e) {
    toast.error(e instanceof Error ? e.message : '设置失败')
  } finally {
    focusBusy.value = false
  }
}

async function releaseFocus(): Promise<void> {
  const target = detail.value
  if (!target) return
  focusBusy.value = true
  try {
    await focusApi.act(target.id, 'release', '手动移出')
    await loadFocus()
    toast.success(`已把 ${target.name} 移出重点关系（人和记录都还在）`)
  } catch (e) {
    toast.error(e instanceof Error ? e.message : '移出失败')
  } finally {
    focusBusy.value = false
  }
}

async function toggleFocusLock(): Promise<void> {
  const target = detail.value
  if (!target) return
  const current = focusPositionOf(target.id)
  if (!current) return
  focusBusy.value = true
  try {
    await focusApi.act(target.id, current.locked ? 'unlock' : 'lock')
    await loadFocus()
  } catch (e) {
    toast.error(e instanceof Error ? e.message : '锁定切换失败')
  } finally {
    focusBusy.value = false
  }
}

async function addProfileItem(): Promise<void> {
  const target = detail.value
  const value = newProfileValue.value.trim()
  if (!target || value === '') {
    toast.error('先写下要记的内容')
    return
  }
  savingProfile.value = true
  try {
    await profileApi.add(target.id, newProfileAttribute.value, value)
    newProfileValue.value = ''
    await loadProfile(target.id)
    toast.success('已记下')
  } catch (e) {
    toast.error(e instanceof Error ? e.message : '保存失败')
  } finally {
    savingProfile.value = false
  }
}

function startCorrect(item: ProfileItem): void {
  editingProfileId.value = item.id
  editingProfileValue.value = item.value
}

function cancelCorrect(): void {
  editingProfileId.value = ''
  editingProfileValue.value = ''
}

async function profileFeedback(item: ProfileItem, feedback: 'correct' | 'out_of_date' | 'not_about_me', corrected?: string): Promise<void> {
  const target = detail.value
  if (!target) return
  let value: string | undefined
  if (feedback === 'correct') {
    value = (corrected ?? editingProfileValue.value).trim()
    if (value === '') return
  }
  savingProfile.value = true
  try {
    await profileApi.feedback(item.id, feedback, value)
    cancelCorrect()
    await loadProfile(target.id)
    toast.success(feedback === 'not_about_me' ? '已标记为「不是我」并从提示里移除' : '已更新')
  } catch (e) {
    toast.error(e instanceof Error ? e.message : '更新失败')
  } finally {
    savingProfile.value = false
  }
}

function openRename(contact: Contact): void {
  renameTarget.value = contact
  renameText.value = contact.name
}

async function saveRename(): Promise<void> {
  const target = renameTarget.value
  const name = renameText.value.trim()
  if (!target) return
  if (!name) {
    toast.error('名字不能为空')
    return
  }
  saving.value = true
  try {
    await contactsApi.update(target.id, botId.value, { name })
    renameTarget.value = null
    toast.success('已保存')
    await load()
  } catch (e) {
    toast.error(errText(e))
  } finally {
    saving.value = false
  }
}

function openRelation(): void {
  if (contacts.value.length < 2) {
    toast.info('至少需要两个联系人才有「关系」')
    return
  }
  relationForm.value = { fromId: '', toId: '', type: '', description: '' }
  relationOpen.value = true
}

async function saveRelation(): Promise<void> {
  const f = relationForm.value
  if (!f.fromId || !f.toId) {
    toast.error('请选择关系两侧的联系人')
    return
  }
  if (f.fromId === f.toId) {
    toast.error('不能和自己建立关系')
    return
  }
  relationSaving.value = true
  try {
    await relationsApi.create(botId.value, {
      fromContactId: f.fromId,
      toContactId: f.toId,
      type: f.type.trim(),
      description: f.description.trim(),
    })
    relationOpen.value = false
    toast.success('关系已保存')
    await load()
  } catch (e) {
    toast.error(errText(e))
  } finally {
    relationSaving.value = false
  }
}

function goChat(contact: Contact): void {
  void router.push({ path: '/chat', query: { sender: contact.id } })
}

function initials(name: string): string {
  return name.trim().slice(0, 1).toUpperCase() || '?'
}

function profileEntries(profile: Record<string, unknown> | null): Array<{ key: string; value: string }> {
  if (!profile) return []
  return Object.entries(profile)
    .filter(([, value]) => value !== null && value !== undefined && value !== '')
    .map(([key, value]) => ({
      key,
      value: typeof value === 'object' ? JSON.stringify(value) : String(value),
    }))
}

watch(botId, () => void load())
onMounted(() => {
  void bots.bootstrap()
  void load()
})
</script>

<template>
  <PageShell
    title="联系人"
    description="她认识的人。名字与关系网决定她怎么称呼、怎么对待每个人。"
  >
    <template #actions>
      <Button
        variant="outline"
        :disabled="!botId"
        @click="openRelation"
      >
        <Plus />
        添加关系
      </Button>
    </template>

    <Empty v-if="!botId">
      <EmptyHeader>
        <EmptyTitle>还没有可用的「她」</EmptyTitle>
        <EmptyDescription>先完成引导或创建一个角色卡，联系人属于她的世界。</EmptyDescription>
      </EmptyHeader>
    </Empty>

    <template v-else>
      <div class="space-y-6">
      <CalloutBanner
        v-if="loadError"
        tone="destructive"
        title="联系人加载失败"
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

      <div
        v-else
        class="mb-4 max-w-xs"
      >
        <Input
          v-model="search"
          placeholder="搜索名字、简介或渠道 ID"
          aria-label="搜索联系人"
        />
      </div>

      <InlineLoadingRow
        v-if="loading && contacts.length === 0"
        surface="tab"
        size="md"
      >
        正在读取联系人…
      </InlineLoadingRow>

      <Empty
        v-else-if="contacts.length === 0"
      >
        <EmptyHeader>
          <EmptyTitle>还没有联系人</EmptyTitle>
          <EmptyDescription>
            联系人会在有人通过网页、微信、QQ、Telegram 等渠道和她说话后自动出现。
          </EmptyDescription>
        </EmptyHeader>
      </Empty>

      <Empty
        v-else-if="filtered.length === 0"
      >
        <EmptyHeader>
          <EmptyTitle>没有匹配的联系人</EmptyTitle>
          <EmptyDescription>换个关键词试试。</EmptyDescription>
        </EmptyHeader>
      </Empty>

      <div
        v-else
        class="grid grid-cols-1 gap-4 sm:grid-cols-2"
      >
        <SurfaceCard
          v-for="contact in filtered"
          :key="contact.id"
        >
          <div class="flex items-start gap-3">
            <Avatar class="size-10">
              <AvatarFallback>{{ initials(contact.name) }}</AvatarFallback>
            </Avatar>
            <div class="min-w-0 flex-1 space-y-1">
              <div class="flex flex-wrap items-center gap-2">
                <p class="truncate text-control font-medium text-foreground">
                  {{ contact.name }}
                </p>
                <Badge
                  v-if="contact.isOwner"
                  variant="info"
                >
                  唯一喜欢的人
                </Badge>
                <Badge
                  v-if="contact.blocked"
                  variant="destructive"
                >
                  已屏蔽
                </Badge>
                <Badge
                  v-if="contact.channel"
                  variant="secondary"
                >
                  {{ contact.channel }}
                </Badge>
              </div>
              <p class="line-clamp-2 text-body text-muted-foreground">
                {{ contact.brief || '还没有简介' }}
              </p>
              <p class="text-caption text-muted-foreground">
                最近活跃：{{ fmtAgo(contact.lastActiveAt) }}
              </p>
            </div>
          </div>
          <div class="mt-3 flex flex-wrap items-center gap-1">
            <Button
              variant="outline"
              size="sm"
              @click="openDetail(contact)"
            >
              <UserRound />
              详情
            </Button>
            <Button
              variant="ghost"
              size="sm"
              @click="openRename(contact)"
            >
              改名
            </Button>
            <Button
              variant="ghost"
              size="sm"
              @click="goChat(contact)"
            >
              <MessageCircle />
              去聊天
            </Button>
          </div>
        </SurfaceCard>
      </div>
      </div>
    </template>

    <!-- 详情 -->
    <Dialog
      :open="detail !== null"
      @update:open="(open) => { if (!open) detail = null }"
    >
      <DialogPanel width="2xl">
        <DialogHeader>
          <DialogTitle>{{ detail?.name ?? '联系人' }}</DialogTitle>
        </DialogHeader>
        <DialogBody class="space-y-6">
          <SettingsSection title="资料">
            <SettingsRow label="标识">
              <span class="font-mono text-caption text-muted-foreground">{{ detail?.id }}</span>
            </SettingsRow>
            <SettingsRow
              label="最近活跃"
              :divider="profileEntries(detail?.profile ?? null).length > 0"
            >
              <span class="text-body text-foreground">{{ fmtAgo(detail?.lastActiveAt) }}</span>
            </SettingsRow>
            <SettingsRow
              v-for="(entry, index) in profileEntries(detail?.profile ?? null)"
              :key="entry.key"
              :label="entry.key"
              align="start"
              :divider="index < profileEntries(detail?.profile ?? null).length - 1"
            >
              <span class="max-w-[60%] whitespace-pre-wrap break-words text-body text-muted-foreground">{{ entry.value }}</span>
            </SettingsRow>
            <div
              v-if="profileEntries(detail?.profile ?? null).length === 0"
              class="px-4 pb-3 text-caption text-muted-foreground"
            >
              还没有画像资料。
            </div>
          </SettingsSection>

          <SettingsSection title="她记下的">
            <template #actions>
              <span class="text-caption text-muted-foreground">
                {{ detailProfile.filter((i) => i.status === 'active').length }} 条在用
              </span>
            </template>
            <InlineLoadingRow
              v-if="profileLoading"
              size="sm"
              surface="card-row"
            >
              读取中…
            </InlineLoadingRow>
            <div
              v-else-if="detailProfile.length === 0"
              class="px-4 py-4 text-body text-muted-foreground"
            >
              还没有结构化的认识。她说过的称呼、喜欢的、忌口会记在这里。
            </div>
            <SettingsRow
              v-for="(item, index) in detailProfile"
              :key="item.id"
              :label="item.label"
              align="start"
              :divider="index < detailProfile.length - 1"
            >
              <div class="flex w-full flex-col gap-2">
                <div class="flex items-center gap-2">
                  <span
                    class="flex-1 break-words text-body"
                    :class="item.status === 'active' ? 'text-foreground' : 'text-muted-foreground line-through'"
                  >{{ item.value }}</span>
                  <span class="shrink-0 rounded bg-muted px-1.5 py-0.5 text-caption text-muted-foreground">
                    {{ profileConfidenceLabel(item.confidence) }} · {{ profileSourceLabel(item.source) }}
                  </span>
                  <span
                    v-if="item.status === 'superseded'"
                    class="shrink-0 text-caption text-muted-foreground"
                  >已过时</span>
                  <span
                    v-else-if="item.status === 'rejected'"
                    class="shrink-0 text-caption text-muted-foreground"
                  >已否认</span>
                </div>
                <div
                  v-if="item.status === 'active'"
                  class="flex items-center gap-1"
                >
                  <template v-if="editingProfileId === item.id">
                    <Input v-model="editingProfileValue" class="h-8 flex-1" autofocus aria-label="改成什么" @keyup.enter="profileFeedback(item, 'correct')" />
                    <Button variant="ghost" size="sm" :disabled="savingProfile" @click="cancelCorrect">取消</Button>
                    <Button size="sm" :loading="savingProfile" @click="profileFeedback(item, 'correct')">保存</Button>
                  </template>
                  <template v-else>
                    <Button variant="ghost" size="sm" :disabled="savingProfile" @click="startCorrect(item)">纠正</Button>
                    <Button variant="ghost" size="sm" :disabled="savingProfile" @click="profileFeedback(item, 'out_of_date')">过时了</Button>
                    <Button variant="ghost" size="sm" :disabled="savingProfile" @click="profileFeedback(item, 'not_about_me')">不是我</Button>
                  </template>
                </div>
              </div>
            </SettingsRow>
            <SettingsRow label="加一条" stack="sm">
              <div class="flex w-full items-center gap-2">
                <Select v-model="newProfileAttribute">
                  <SelectTrigger class="w-40" aria-label="条目类型"><SelectValue /></SelectTrigger>
                  <SelectContent>
                    <SelectItem v-for="a in PROFILE_ATTRIBUTES" :key="a.value" :value="a.value">{{ a.label }}</SelectItem>
                  </SelectContent>
                </Select>
                <Input v-model="newProfileValue" placeholder="例如：乌龙茶" class="flex-1" @keyup.enter="addProfileItem" />
                <Button size="sm" :loading="savingProfile" @click="addProfileItem">记下</Button>
              </div>
            </SettingsRow>
          </SettingsSection>

          <SettingsSection title="心迹">
            <template #actions>
              <span class="text-caption text-muted-foreground">
                {{ detailTraces.length }} 条
              </span>
            </template>
            <InlineLoadingRow
              v-if="tracesLoading"
              size="sm"
              surface="card-row"
            >
              读取中…
            </InlineLoadingRow>
            <div
              v-else-if="detailTraces.length === 0"
              class="px-4 py-4 text-body text-muted-foreground"
            >
              她还没写下关于这个人的心迹。
            </div>
            <SettingsRow
              v-for="(trace, index) in detailTraces"
              :key="trace.id"
              :label="fmtTraceTime(trace.createdAt)"
              align="start"
              :divider="index < detailTraces.length - 1"
            >
              <div class="flex w-full items-start gap-2">
                <span class="flex-1 whitespace-pre-wrap break-words text-body text-muted-foreground">{{ trace.body }}</span>
                <Button variant="ghost" size="sm" :disabled="traceBusy" @click="removeTrace(trace)">删除</Button>
              </div>
            </SettingsRow>
            <div class="px-4 pb-3 text-caption text-muted-foreground">
              心迹只属于这个人：她自己写，别人看不到，也不会因为这里查看就出现在别的会话里。
            </div>
          </SettingsSection>

          <SettingsSection title="重点关系">
            <SettingsRow
              v-if="isPrimary(detail?.id ?? '')"
              label="固定位置"
              description="这是唯一固定的一位，不会被自动换掉"
            >
              <span class="text-body text-muted-foreground">一直是</span>
            </SettingsRow>
            <SettingsRow
              v-else
              label="当前状态"
              description="重点关系只影响她分配多少注意力，不是给谁排名，也不会通知对方"
            >
              <span class="text-body text-muted-foreground">
                {{ focusPositionOf(detail?.id ?? '') ? '在可变重点位里' : '不在重点位里' }}
              </span>
            </SettingsRow>
            <SettingsRow
              v-if="!isPrimary(detail?.id ?? '') && focusPositionOf(detail?.id ?? '')"
              label="锁定"
              description="锁定后她自己不会把它换掉"
            >
              <Switch
                aria-label="锁定这个重点位置"
                :model-value="focusPositionOf(detail?.id ?? '')?.locked ?? false"
                :disabled="focusBusy"
                @update:model-value="toggleFocusLock"
              />
            </SettingsRow>
            <template #footer>
              <Button
                v-if="!isPrimary(detail?.id ?? '') && !focusPositionOf(detail?.id ?? '')"
                :loading="focusBusy"
                :disabled="(focus?.positions.filter((p) => p.state !== 'dormant').length ?? 0) >= (focus?.capacity ?? 3)"
                @click="placeFocus"
              >
                放进重点关系
              </Button>
              <!-- A locked position cannot be released: the service refuses it.
                   Offering an enabled button that always fails is worse than
                   saying why. -->
              <Button
                v-else-if="!isPrimary(detail?.id ?? '')"
                variant="outline"
                :loading="focusBusy"
                :disabled="focusPositionOf(detail?.id ?? '')?.locked ?? false"
                :title="focusPositionOf(detail?.id ?? '')?.locked ? '先在上面关掉锁定再移出' : undefined"
                @click="releaseFocus"
              >
                {{ focusPositionOf(detail?.id ?? '')?.locked ? '已锁定，需先解锁' : '移出重点关系' }}
              </Button>
            </template>
          </SettingsSection>

          <SettingsSection title="记忆速览">
            <InlineLoadingRow
              v-if="detailLoading"
              size="sm"
              surface="card-row"
            >
              读取记忆…
            </InlineLoadingRow>
            <div
              v-else-if="detailMemories.length === 0"
              class="px-4 py-6 text-center text-body text-muted-foreground"
            >
              她和这个人还没有形成长期记忆。
            </div>
            <template v-else>
              <SettingsRow
                v-for="(memory, index) in detailMemories"
                :key="memory.id"
                :label="memory.content"
                :description="`${memory.category} · 重要度 ${memory.importance}`"
                align="start"
                :divider="index < detailMemories.length - 1"
              />
            </template>
          </SettingsSection>

          <SettingsSection title="关系">
            <div
              v-if="detail && relationsOf(detail.id).length === 0"
              class="px-4 py-6 text-center text-body text-muted-foreground"
            >
              还没有记录关系。
            </div>
            <SettingsRow
              v-for="(relation, index) in detail ? relationsOf(detail.id) : []"
              :key="relation.id"
              :label="`${relation.fromName} → ${relation.toName}`"
              :description="[relation.type, relation.description].filter(Boolean).join(' · ')"
              :divider="index < (detail ? relationsOf(detail.id).length : 0) - 1"
            />
          </SettingsSection>
        </DialogBody>
        <DialogFooter>
          <Button
            v-if="detail"
            variant="outline"
            @click="openRename(detail)"
          >
            改名
          </Button>
          <Button
            v-if="detail"
            @click="goChat(detail)"
          >
            <MessageCircle />
            去聊天
          </Button>
          <Button
            variant="outline"
            @click="detail = null"
          >
            关闭
          </Button>
        </DialogFooter>
      </DialogPanel>
    </Dialog>

    <!-- 改名 -->
    <Dialog
      :open="renameTarget !== null"
      @update:open="(open) => { if (!open) renameTarget = null }"
    >
      <DialogPanel width="lg" footer>
        <DialogHeader>
          <DialogTitle>联系人改名</DialogTitle>
        </DialogHeader>
        <DialogBody>
          <FormStack>
            <FieldStack
              label="名字"
              help="她会用这个名字称呼对方；不会改动渠道里的真实昵称。"
            >
              <Input v-model="renameText" />
            </FieldStack>
          </FormStack>
        </DialogBody>
        <DialogFooter>
          <Button
            variant="outline"
            @click="renameTarget = null"
          >
            取消
          </Button>
          <Button
            :loading="saving"
            :disabled="!renameText.trim()"
            @click="saveRename"
          >
            保存
          </Button>
        </DialogFooter>
      </DialogPanel>
    </Dialog>

    <!-- 添加关系 -->
    <Dialog
      :open="relationOpen"
      @update:open="(open) => { relationOpen = open }"
    >
      <DialogPanel width="lg" footer>
        <DialogHeader>
          <DialogTitle>添加关系</DialogTitle>
        </DialogHeader>
        <DialogBody>
          <FormStack>
            <div class="grid gap-4 sm:grid-cols-2">
              <FieldStack label="从">
                <Select v-model="relationForm.fromId">
                  <SelectTrigger class="w-full">
                    <SelectValue placeholder="选择联系人" />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem
                      v-for="c in contacts"
                      :key="c.id"
                      :value="c.id"
                    >
                      {{ c.name }}
                    </SelectItem>
                  </SelectContent>
                </Select>
              </FieldStack>
              <FieldStack label="到">
                <Select v-model="relationForm.toId">
                  <SelectTrigger class="w-full">
                    <SelectValue placeholder="选择联系人" />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem
                      v-for="c in contacts"
                      :key="c.id"
                      :value="c.id"
                    >
                      {{ c.name }}
                    </SelectItem>
                  </SelectContent>
                </Select>
              </FieldStack>
            </div>
            <FieldStack
              label="关系"
              help="例如：朋友 / 家人 / 同事 / 前任。"
            >
              <Input v-model="relationForm.type" />
            </FieldStack>
            <FieldStack
              label="说明"
              help="可选。她会在合适的话题里想起来。"
            >
              <Input v-model="relationForm.description" />
            </FieldStack>
          </FormStack>
        </DialogBody>
        <DialogFooter>
          <Button
            variant="outline"
            @click="relationOpen = false"
          >
            取消
          </Button>
          <Button
            :loading="relationSaving"
            :disabled="!relationForm.fromId || !relationForm.toId"
            @click="saveRelation"
          >
            保存
          </Button>
        </DialogFooter>
      </DialogPanel>
    </Dialog>
  </PageShell>
</template>
