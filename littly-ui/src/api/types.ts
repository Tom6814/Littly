export interface NowState {
  instance_id?: string
  doing?: string
  feeling?: string
  situation?: string[] | null
  open_loops?: string[] | null
  updated_at?: string
}

export interface RuntimeStatus {
  instance_id: string
  activity: string
  background_tokens_today: number
  background_token_limit: number
  background_budget_pressure: number
  latest_change_seq: number
  dream_cursor: number
  pending_growth_proposals: number
}

export interface SourceEvent {
  id: string
  instance_id?: string
  person_id?: string
  conversation_id?: string
  conversation_type?: string
  channel?: string
  actor_id?: string
  audience_scope?: string
  audience_people_ids?: string[]
  role?: string
  kind?: string
  content: string
  payload?: Record<string, unknown>
  occurred_at?: string
  recorded_at?: string
  time_precision?: string
  correlation_id?: string
  lifecycle?: string
}

export interface EventRevision {
  id: string
  event_id: string
  kind: string
  content?: string
  reason?: string
  created_by?: string
  created_at?: string
}

export interface HistoryMessage {
  id: string
  role: 'user' | 'assistant'
  content: string
  occurred_at: string
  recorded_at?: string
  time_precision?: string
  correlation_id?: string
  actor_id?: string
  pending?: boolean
  failed?: boolean
}

export interface Goal {
  id: string
  instance_id?: string
  text: string
  kind: string
  status: string
  source_event_id?: string
  target_person_id?: string
  due_at?: string
  due_text?: string
  created_at?: string
  updated_at?: string
}

export interface WorkspaceItem {
  id: string
  kind?: string
  title: string
  body: string
  source_event_ids?: string[]
  updated_at?: string
}

export interface MemoryItem {
  id: string
  text: string
  kind: string
  audience_scope: string
  audience_people_ids?: string[]
  source_event_ids: string[]
  confidence: number
  uncertain: boolean
  lifecycle: string
  pinned: boolean
  recall_count: number
  recall_score: number
  created_at: string
  updated_at: string
  last_recalled_at?: string
  source_occurred_from?: string
  source_occurred_to?: string
}

export interface KnowledgeItem {
  id: string
  title?: string
  text: string
  origin?: string
  document_id: string
  span: string
  audience_scope?: string
  created_at?: string
  updated_at?: string
}

export interface Person {
  id: string
  display_name?: string
  nickname?: string
  timezone?: string
  tier?: string
  relationship?: string
  boundaries?: string[]
  important?: boolean
  brief?: string
  created_at?: string
  updated_at?: string
}

export interface ChannelAccount {
  id: string
  person_id: string
  channel: string
  external_id: string
  conversation_id?: string
  verified: boolean
  updated_at?: string
}

export interface RelationshipAssessment {
  id: string
  person_id: string
  tier?: string
  relationship?: string
  boundaries?: string[]
  brief?: string
  summary?: string
  source_event_ids?: string[]
  certainty: 'confirmed' | 'speculative' | 'contested' | string
  needs_confirmation?: boolean
  confirmation_question?: string
  supersedes_id?: string
  created_by?: string
  created_at?: string
}

export interface SelfState {
  instance_id?: string
  immutable_base?: string
  public_addendum?: string
  version?: number
  updated_at?: string
}

export interface SelfRevision {
  version: number
  public_addendum?: string
  summary?: string
  diff_from_previous?: string
  created_at?: string
}

export interface GrowthProposal {
  id: string
  outcome: 'no_change' | 'observation' | 'revision' | string
  scope?: string
  summary?: string
  observation?: string
  base_version?: number
  public_self_draft?: string
  evidence_event_ids?: string[]
  status: string
  created_at?: string
  updated_at?: string
}

export interface BudgetSnapshot {
  background_tokens_today: number
  daily_limit: number
  pressure: number
  proactive_interruptions_today: number
}


export interface ChannelCardContactSetting {
  account?: string
  qr_text?: string
  visible: boolean
}

export interface ChannelPluginSetting {
  name: string
  display_name?: string
  channels: string[]
  url: string
  disabled?: boolean
  capabilities?: {
    text?: boolean
    images?: boolean
    reply?: boolean
    group?: boolean
    edit?: boolean
    withdraw?: boolean
    receipts?: boolean
    rate_limit?: boolean
    presence?: boolean
  }
  card_contact?: ChannelCardContactSetting | null
  timeout_seconds?: number
  secret?: string
  secret_set?: boolean
}

export interface ChannelPluginHealth {
  name: string
  display_name?: string
  channels: string[]
  url?: string
  disabled?: boolean
  capabilities?: {
    text?: boolean
    images?: boolean
    reply?: boolean
    group?: boolean
    edit?: boolean
    withdraw?: boolean
    receipts?: boolean
    rate_limit?: boolean
    presence?: boolean
  }
  inbound_accepted?: number
  inbound_rejected?: number
  outbound_attempts?: number
  outbound_sent?: number
  last_inbound_at?: string
  last_outbound_at?: string
  last_error?: string
  last_error_at?: string
}

export interface TraceSummary {
  correlation_id: string
  turn_id: string
  route: string
  provider: string
  model: string
  status: string
  rounds: number
  tool_count: number
  started_at: string
  ended_at: string
  redacted: boolean
  truncated: boolean
}

export interface ModelCallRecord {
  id: string
  provider: string
  model: string
  route: string
  correlation_id: string
  turn_id: string
  round: number
  thinking_enabled: boolean
  status: string
  error_message?: string
  reasoning_content?: string
  content?: string
  reasoning_origin?: string
  reasoning_state?: string
  content_state?: string
  started_at: string
  ended_at: string
  redacted: boolean
  truncated: boolean
  usage?: {
    prompt_tokens?: number
    completion_tokens?: number
    total_tokens?: number
  }
  memory_refs?: string[]
}

export interface ToolExecutionRecord {
  id: string
  model_call_id: string
  correlation_id: string
  round: number
  call_id: string
  tool_name: string
  arguments_json?: unknown
  status: string
  result_content?: string
  error_class?: string
  error_message?: string
  untrusted: boolean
  started_at: string
  ended_at: string
  redacted: boolean
  truncated: boolean
}

export interface TraceReplay {
  correlation_id: string
  model_calls?: ModelCallRecord[]
  tool_executions?: ToolExecutionRecord[]
}

export interface TraceHealth {
  model_write_failures?: number
  tool_write_failures?: number
  last_model_write_success_at?: string
  persisted_model_calls?: number
  degraded?: boolean
}

export interface ProviderDescriptor {
  format: string
  label: string
  description: string
  default_base_url: string
  requires_api_key: boolean
  supports_images: boolean
  supports_tools: boolean
  supports_thinking: boolean
  default_model: string
  is_dev_offline: boolean
}

export interface PublicModelConfig {
  format: string
  base_url: string
  model: string
  has_api_key: boolean
  api_key_source: string
  api_key_masked?: string
  thinking: string
  reasoning_effort: string
  stream: string
  timeout_seconds: number
}

export interface SetupCheckItem {
  id: string
  label: string
  status: string
  detail: string
  duration_ms?: number
}

export interface SetupTestReport {
  ok: boolean
  tested_at: string
  summary: string
  error_code?: string
  checks: SetupCheckItem[]
  model_config_version?: number
}

export interface SetupChecklistItem {
  id: string
  title: string
  level: string
  status: string
  detail: string
}

export interface SetupStatus {
  state: string
  initialized: boolean
  can_complete: boolean
  verification_stale?: boolean
  main_model: PublicModelConfig
  growth_model?: PublicModelConfig | null
  providers: ProviderDescriptor[]
  runtime_checks: SetupCheckItem[]
  checklist: SetupChecklistItem[]
  last_test?: SetupTestReport | null
}



export interface SetupCompleteResponse extends SetupStatus {
  owner_token?: string
}


export interface CardContactMethod {
  id: string
  channel: string
  label?: string
  account?: string
  qr_text?: string
  visible: boolean
}

export interface PersonalCard {
  name: string
  nickname?: string
  avatar_url?: string
  contacts: CardContactMethod[]
  updated_at?: string
  initialized: boolean
}

export interface IdentityProfile {
  instance_id?: string
  name: string
  nickname?: string
  birth_date?: string
  created_at?: string
  updated_at?: string
}

export interface IdentitySeedItem {
  text: string
  source: 'explicit' | 'normalized' | 'inferred' | 'system'
  evidence?: string
  confirmed?: boolean
}

export interface IdentitySeed {
  instance_id?: string
  version: number
  summary: string
  identity: IdentitySeedItem[]
  background: IdentitySeedItem[]
  personality_tendencies: IdentitySeedItem[]
  interests: IdentitySeedItem[]
  expression_style: IdentitySeedItem[]
  relationship_starting_point: IdentitySeedItem[]
  values_and_boundaries: IdentitySeedItem[]
  ambiguities: string[]
  conflicts: string[]
  not_specified: string[]
  created_at?: string
  updated_at?: string
}

export interface IdentitySeedResponse {
  found: boolean
  seed?: IdentitySeed
  already_exists?: boolean
  fingerprint?: string
}

export interface WorkContract {
  id: string
  kind?: string
  origin?: string
  title?: string
  objective?: string
  goal?: string
  risk_tier?: string
  status: string
  output_artifact?: string
  created_at?: string
  updated_at?: string
}

export interface ChangeReceipt {
  id: string
  work_unit_id: string
  action?: string
  summary?: string
  artifact_path?: string
  created_at?: string
}
