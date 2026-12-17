import type {
  BudgetSnapshot,
  ChangeReceipt,
  ChannelAccount,
  EventRevision,
  Goal,
  GrowthProposal,
  HistoryMessage,
  KnowledgeItem,
  MemoryItem,
  NowState,
  Person,
  RelationshipAssessment,
  RuntimeStatus,
  SelfRevision,
  SelfState,
  SourceEvent,
  TraceHealth,
  ChannelPluginHealth,
  TraceReplay,
  TraceSummary,
  WorkContract,
  WorkspaceItem,
} from './types'

export class ApiError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

const TOKEN_STORAGE_KEY = 'littly_v3_owner_token'

export function getStoredToken(): string {
  try {
    return sessionStorage.getItem(TOKEN_STORAGE_KEY) || ''
  } catch {
    return ''
  }
}

export function setStoredToken(token: string): void {
  try {
    const trimmed = token.trim()
    if (trimmed) {
      sessionStorage.setItem(TOKEN_STORAGE_KEY, trimmed)
    } else {
      sessionStorage.removeItem(TOKEN_STORAGE_KEY)
    }
  } catch {
    // ignore
  }
}

function toSnakeKey(key: string): string {
  if (!/[A-Z]/.test(key)) return key
  return key
    .replace(/([A-Z]+)([A-Z][a-z])/g, '$1_$2')
    .replace(/([a-z0-9])([A-Z])/g, '$1_$2')
    .toLowerCase()
}

function normalizeKeys<T>(input: unknown): T {
  if (Array.isArray(input)) {
    return input.map((v) => normalizeKeys(v)) as T
  }
  if (input && typeof input === 'object') {
    const out: Record<string, unknown> = {}
    for (const [k, v] of Object.entries(input as Record<string, unknown>)) {
      out[toSnakeKey(k)] = normalizeKeys(v)
    }
    return out as T
  }
  return input as T
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const headers = new Headers(init?.headers)
  const token = getStoredToken()
  if (token) {
    headers.set('Authorization', `Bearer ${token}`)
  }
  if (init?.body && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json')
  }
  const resp = await fetch(path, { ...init, headers })
  const text = await resp.text()
  let data: unknown = null
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = { error: text }
    }
  }
  if (!resp.ok) {
    const msg =
      typeof data === 'object' && data && 'error' in data && typeof (data as { error: unknown }).error === 'string'
        ? (data as { error: string }).error
        : `请求失败 (${resp.status})`
    throw new ApiError(resp.status, msg)
  }
  return normalizeKeys<T>(data)
}

export const api = {
  setupStatus: () => request<import('./types').SetupStatus>('/v3/setup/status'),
  saveSetupConfig: (payload: {
    main_model: {
      format: string
      base_url?: string
      model: string
      api_key?: string
      clear_api_key?: boolean
      thinking?: string
      reasoning_effort?: string
      stream?: string
      timeout_seconds?: number
    }
    growth_model?: {
      enabled: boolean
      format?: string
      base_url?: string
      model?: string
      api_key?: string
      clear_api_key?: boolean
    }
  }) =>
    request<import('./types').SetupStatus>('/v3/setup/config', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  testSetupConnection: (verifyTools: boolean) =>
    request<import('./types').SetupTestReport>('/v3/setup/test', {
      method: 'POST',
      body: JSON.stringify({ verify_tools: verifyTools }),
    }),
  completeSetup: () =>
    request<import('./types').SetupCompleteResponse>('/v3/setup/complete', {
      method: 'POST',
      body: JSON.stringify({}),
    }),

  parseIdentitySeed: (description: string) =>
    request<{ seed: import('./types').IdentitySeed }>('/v3/setup/identity-seed/parse', {
      method: 'POST',
      body: JSON.stringify({ description }),
    }).then((r) => r.seed),
  confirmIdentitySeed: (seed: import('./types').IdentitySeed) =>
    request<import('./types').IdentitySeedResponse>('/v3/setup/identity-seed/confirm', {
      method: 'POST',
      body: JSON.stringify({ seed }),
    }),
  getIdentitySeed: () => request<import('./types').IdentitySeedResponse>('/v3/setup/identity-seed'),

  getIdentityProfile: () => request<import('./types').IdentityProfile>('/v3/setup/identity-profile'),
  saveIdentityProfile: (payload: { name: string; nickname?: string; birth_date?: string }) =>
    request<import('./types').IdentityProfile>('/v3/setup/identity-profile', {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),

  publicCard: () => request<import('./types').PersonalCard>('/v3/card'),
  cardSettings: () => request<import('./types').PersonalCard>('/v3/card/settings'),
  saveCardSettings: (contacts: import('./types').CardContactMethod[]) =>
    request<import('./types').PersonalCard>('/v3/card/settings', {
      method: 'PUT',
      body: JSON.stringify({ contacts }),
    }),
  uploadCardAvatar: (file: File) =>
    request<import('./types').PersonalCard>('/v3/card/avatar', {
      method: 'POST',
      headers: { 'Content-Type': file.type },
      body: file,
    }),
  deleteCardAvatar: () =>
    request<import('./types').PersonalCard>('/v3/card/avatar', {
      method: 'DELETE',
    }),

  now: () => request<NowState>('/v3/now'),
  status: () => request<RuntimeStatus>('/v3/status'),
  budget: () => request<BudgetSnapshot>('/v3/budget'),

  channelPlugins: () =>
    request<{ plugins: ChannelPluginHealth[] }>('/v3/gateway/plugins').then((r) => r.plugins || []),
  channelPluginSettings: () =>
    request<{ plugins: import('./types').ChannelPluginSetting[] }>('/v3/gateway/plugins/settings').then((r) => r.plugins || []),
  saveChannelPluginSettings: (plugins: import('./types').ChannelPluginSetting[]) =>
    request<{ plugins: import('./types').ChannelPluginSetting[] }>('/v3/gateway/plugins/settings', {
      method: 'PUT',
      body: JSON.stringify({ plugins }),
    }).then((r) => r.plugins || []),

  activities: (limit = 20) =>
    request<{ activities: SourceEvent[] }>(`/v3/activities?limit=${limit}`).then((r) => r.activities || []),

  goals: (status = 'open') =>
    request<{ goals: Goal[] }>(`/v3/goals?status=${encodeURIComponent(status)}`).then((r) => r.goals || []),

  updateGoalStatus: (id: string, status: string) =>
    request<Goal>('/v3/goals/status', {
      method: 'POST',
      body: JSON.stringify({ id, status }),
    }),

  workspace: () =>
    request<{ items: WorkspaceItem[] }>('/v3/workspace').then((r) => r.items || []),

  putWorkspace: (payload: { kind: string; title: string; body: string }) =>
    request<WorkspaceItem>('/v3/workspace', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  history: (conversationId = 'local', limit = 60) =>
    request<{ events: HistoryMessage[] }>(
      `/v3/history?conversation_id=${encodeURIComponent(conversationId)}&limit=${limit}`,
    ).then((r) => r.events || []),

  chat: (payload: {
    request_key: string
    conversation_id: string
    conversation_type?: string
    channel?: string
    actor_id: string
    peer_id: string
    content: string
  }) =>
    request<{
      turn?: { id?: string; correlation_id?: string }
      assistant_event?: SourceEvent
      response?: { content?: string }
    }>('/v3/chat', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  pollChannel: (after = 0) =>
    request<{
      messages: Array<{ conversation_id?: string; content?: string; created_at?: string }>
      next: number
    }>(`/v3/channel/poll?after=${after}`),

  putPresence: (payload: { person_id: string; channel: string; state: string; detail?: string }) =>
    request<unknown>('/v3/presence', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  eventById: (id: string) =>
    request<{ event: SourceEvent; revisions: EventRevision[] }>(`/v3/events/${encodeURIComponent(id)}`),

  reviseEvent: (payload: { event_id: string; kind: string; reason?: string; content?: string }) =>
    request<{ revision: EventRevision; stale_memories: number }>('/v3/events/revise', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  memories: (q = '', limit = 60) =>
    request<{ memories: MemoryItem[] }>(
      `/v3/memories?q=${encodeURIComponent(q)}&limit=${limit}`,
    ).then((r) => r.memories || []),

  knowledge: (q = '', limit = 60) =>
    request<{ knowledge: KnowledgeItem[] }>(
      `/v3/knowledge?q=${encodeURIComponent(q)}&limit=${limit}`,
    ).then((r) => r.knowledge || []),

  putKnowledge: (payload: {
    title: string
    text: string
    origin: string
    document_id: string
    span: string
    audience_scope: string
  }) =>
    request<KnowledgeItem>('/v3/knowledge', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  people: () =>
    request<{ people: Person[] }>('/v3/people').then((r) => r.people || []),

  putPerson: (payload: {
    id: string
    display_name: string
    nickname?: string
    timezone?: string
    tier?: string
    relationship?: string
    important?: boolean
    brief?: string
  }) =>
    request<Person>('/v3/people', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  personAccounts: (personId: string) =>
    request<{ accounts: ChannelAccount[] }>(
      `/v3/people/${encodeURIComponent(personId)}/accounts`,
    ).then((r) => r.accounts || []),

  bindAccount: (payload: {
    person_id: string
    channel: string
    external_id: string
    conversation_id?: string
    verified: boolean
  }) =>
    request<ChannelAccount>('/v3/accounts/bind', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  relationships: (personId: string) =>
    request<{ assessments: RelationshipAssessment[] }>(
      `/v3/relationships?person_id=${encodeURIComponent(personId)}`,
    ).then((r) => r.assessments || []),

  self: () => request<SelfState>('/v3/self'),

  selfHistory: () =>
    request<{
      revisions: Array<{
        diff_from_previous?: string
        revision?: SelfState
        version?: number
        public_addendum?: string
        summary?: string
        created_at?: string
      }>
    }>('/v3/self/history').then((r) =>
      (r.revisions || []).map(
        (entry): SelfRevision => ({
          version: entry.revision?.version ?? entry.version ?? 0,
          public_addendum: entry.revision?.public_addendum ?? entry.public_addendum,
          summary: entry.summary,
          diff_from_previous: entry.diff_from_previous,
          created_at: entry.revision?.updated_at ?? entry.created_at,
        }),
      ),
    ),

  rollbackSelf: (version: number, reason: string) =>
    request<{ self: SelfState }>('/v3/self/rollback', {
      method: 'POST',
      body: JSON.stringify({ version, reason }),
    }),

  growthProposals: () =>
    request<{ proposals: GrowthProposal[] }>('/v3/growth/proposals').then((r) => r.proposals || []),

  triggerLifeTick: () => request<unknown>('/v3/life/tick', { method: 'POST', body: '{}' }),
  triggerDream: () => request<unknown>('/v3/dream', { method: 'POST', body: '{}' }),
  triggerGrowth: () => request<unknown>('/v3/growth', { method: 'POST', body: '{}' }),
  rebuildProjections: () => request<unknown>('/v3/projections/rebuild', { method: 'POST', body: '{}' }),

  acpTasks: () =>
    request<{ tasks: WorkContract[] }>('/v3/acp/tasks').then((r) => r.tasks || []),
  acpDetail: (id: string) =>
    request<{ task: WorkContract; receipts: ChangeReceipt[]; activities: SourceEvent[] }>(
      `/v3/acp/detail?id=${encodeURIComponent(id)}`,
    ),
  acpArtifact: (id: string) =>
    request<{ task_id: string; artifact: string; content: string; truncated: boolean }>(
      `/v3/acp/artifact?id=${encodeURIComponent(id)}`,
    ),
  stepAcpTask: (id: string) =>
    request<unknown>('/v3/acp/tasks/step', {
      method: 'POST',
      body: JSON.stringify({ id }),
    }),

  traces: (limit = 40) =>
    request<{ traces: TraceSummary[] }>(`/v3/debug/traces?limit=${limit}`).then((r) => r.traces || []),
  reasoningTrace: (correlationId: string) =>
    request<TraceReplay>(`/v3/debug/reasoning?correlation_id=${encodeURIComponent(correlationId)}`),
  reasoningHealth: () => request<TraceHealth>('/v3/debug/reasoning/health'),
  deleteReasoningTrace: (correlationId: string) =>
    request<{ model_calls_deleted: number; tool_executions_deleted: number }>('/v3/debug/reasoning/delete', {
      method: 'POST',
      body: JSON.stringify({ correlation_id: correlationId }),
    }),

  breakGlass: (reason: string, limit = 10) =>
    request<{ audit_event_id: string; items: SourceEvent[] }>('/v3/breakglass', {
      method: 'POST',
      body: JSON.stringify({ reason, limit }),
    }),
}
