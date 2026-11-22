/**
 * 统一 API 客户端。
 * - 基地址：默认空（同源，走 Vite 代理 /api → 127.0.0.1:3000）；可用 VITE_API_BASE 覆盖。
 * - 凭证：httpOnly Cookie JWT（credentials: 'include'）。
 * - 信封：成功 { data: ... }，失败 { error: { code, message } }（中文 message）。
 * - 401：自动跳 /login（登录/注册接口除外）。
 */
export const API_BASE: string = (import.meta.env.VITE_API_BASE ?? '').replace(/\/+$/, '')

export class ApiError extends Error {
  readonly status: number
  readonly code: string

  constructor(status: number, code: string, message: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
  }
}

export type QueryValue = string | number | boolean | null | undefined

function buildUrl(path: string, query?: Record<string, QueryValue>): string {
  const url = `${API_BASE}${path}`
  if (!query) return url
  const search = new URLSearchParams()
  for (const [k, v] of Object.entries(query)) {
    if (v === null || v === undefined || v === '') continue
    search.set(k, String(v))
  }
  const qs = search.toString()
  return qs ? `${url}?${qs}` : url
}

export function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null && !Array.isArray(v)
}

// upstreamDetail returns the diagnostic a handler attached to a failure.
//
// Model providers answer with their own words ("invalid api key", "model not
// found"), and replacing that with "请求失败，请稍后再试" makes every
// misconfiguration look identical — the operator then has nothing to act on.
export function upstreamDetail(body: unknown): string {
  if (!isRecord(body)) return ''
  const detail = body.detail
  if (typeof detail !== 'string') return ''
  return detail.trim()
}

export function readErrorEnvelope(body: unknown): { code: string; message: string } {
  // A handler that carried a diagnostic wins over the generic wording, because
  // it is the only text that says what actually went wrong.
  const detail = upstreamDetail(body)
  if (isRecord(body) && typeof body.code === 'string') {
    // Go Problem responses use stable codes; do not expose private diagnostics.
    const messages: Record<string, string> = {
      'http.unauthorized': '登录已过期，请重新输入管理令牌',
      'http.forbidden': '当前操作没有权限',
      'http.not_found': '内容不存在，请刷新后重试',
      'http.bad_request': '输入格式有误，请检查后重试',
      'http.not_implemented': '此功能尚未接入，请稍后再试',
      'internal': '操作失败，请稍后重试',
    }
    const generic = messages[body.code] ?? '操作未完成，请检查配置后重试'
    return { code: body.code, message: detail !== '' ? `${generic}（${detail}）` : generic }
  }
  if (isRecord(body) && isRecord(body.error)) {
    const code = typeof body.error.code === 'string' ? body.error.code : 'error'
    const message =
      typeof body.error.message === 'string' ? body.error.message : '请求失败，请稍后再试'
    return { code, message }
  }
  if (typeof body === 'string' && body) return { code: 'error', message: body }
  if (detail !== '') return { code: 'error', message: detail }
  return { code: 'error', message: '请求失败，请稍后再试' }
}

/** 信封解包：兼容 {data:...} 与后端直接返回的裸值。 */
export function unwrapData(body: unknown): unknown {
  if (isRecord(body) && 'data' in body && !('error' in body)) return body.data
  return body
}

function redirectToLogin(): void {
  const route = window.location.hash.slice(1)
  if (route.startsWith('/login')) return
  const next = encodeURIComponent(route || '/chat')
  window.location.assign(`/littly/#/login?next=${next}`)
}

export interface RequestOptions {
  method?: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE'
  body?: unknown
  formData?: FormData
  query?: Record<string, QueryValue>
  signal?: AbortSignal
  /** 不让 401 自动跳登录（用于 session bootstrap 探测）。 */
  silentUnauthorized?: boolean
  /** 允许非 2xx 而不抛错（用于契约未就绪的探测接口）。 */
  allowAnyStatus?: boolean
}

export async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const { method = 'GET', body, formData, query, signal, silentUnauthorized, allowAnyStatus } = options

  let res: Response
  try {
    res = await fetch(buildUrl(path, query), {
      method,
      credentials: 'include',
      signal,
      headers: formData ? undefined : body !== undefined ? { 'content-type': 'application/json' } : undefined,
      body: formData ?? (body !== undefined ? JSON.stringify(body) : undefined),
    })
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') throw e
    throw new ApiError(0, 'network_error', '网络连接失败，请检查后端服务是否已启动')
  }

  const text = await res.text()
  let payload: unknown = null
  if (text !== '') {
    try {
      payload = JSON.parse(text) as unknown
    } catch {
      payload = text
    }
  }

  if (!res.ok) {
    const { code, message } = readErrorEnvelope(payload)
    if (res.status === 401 && !silentUnauthorized) redirectToLogin()
    if (allowAnyStatus) return { __status: res.status, __body: payload } as T
    throw new ApiError(res.status, code, message)
  }

  return unwrapData(payload) as T
}

export const http = {
  get: <T>(path: string, query?: Record<string, QueryValue>, opts?: RequestOptions) =>
    request<T>(path, { ...opts, query }),
  post: <T>(path: string, body?: unknown, opts?: RequestOptions) =>
    request<T>(path, { ...opts, method: 'POST', body }),
  put: <T>(path: string, body?: unknown, opts?: RequestOptions) =>
    request<T>(path, { ...opts, method: 'PUT', body }),
  patch: <T>(path: string, body?: unknown, opts?: RequestOptions) =>
    request<T>(path, { ...opts, method: 'PATCH', body }),
  del: <T>(path: string, opts?: RequestOptions) =>
    request<T>(path, { ...opts, method: 'DELETE' }),
  /** multipart 上传（角色卡 PNG / 头像 / 相册）。 */
  upload: <T>(path: string, formData: FormData, opts?: RequestOptions) =>
    request<T>(path, { ...opts, method: 'POST', formData }),
}

/** 窄化助手：数组 / 记录 / 字符串 / 数字 / 布尔。 */
export function pickArray(v: unknown, ...keys: string[]): unknown[] {
  if (Array.isArray(v)) return v
  if (isRecord(v)) {
    for (const k of keys) {
      const hit = v[k]
      if (Array.isArray(hit)) return hit
    }
  }
  return []
}

export function pickRecord(v: unknown, ...keys: string[]): Record<string, unknown> | undefined {
  if (!isRecord(v)) return undefined
  for (const k of keys) {
    const hit = v[k]
    if (isRecord(hit)) return hit
  }
  return v
}

export function asStr(v: unknown): string | undefined {
  return typeof v === 'string' && v !== '' ? v : undefined
}

export function asNum(v: unknown): number | undefined {
  return typeof v === 'number' && Number.isFinite(v) ? v : undefined
}

export function asBool(v: unknown): boolean | undefined {
  return typeof v === 'boolean' ? v : undefined
}

export function firstOf(rec: Record<string, unknown>, ...keys: string[]): unknown {
  for (const k of keys) {
    if (rec[k] !== undefined && rec[k] !== null) return rec[k]
  }
  return undefined
}
