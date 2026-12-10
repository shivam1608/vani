export class ApiError extends Error {
  status: number
  code?: number
  constructor(message: string, status: number, code?: number) {
    super(message)
    this.status = status
    this.code = code
  }
}

type Init = RequestInit & { token?: string }

export async function api<T = any>(path: string, init: Init = {}): Promise<T> {
  const headers = new Headers(init.headers)
  if (!headers.has('Content-Type') && init.body) headers.set('Content-Type', 'application/json')
  if (init.token) headers.set('X-Setup-Token', init.token)
  const res = await fetch(path, {
    credentials: 'include',
    ...init,
    headers,
  })
  const text = await res.text()
  let data: any = null
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = { error: text }
    }
  }
  if (!res.ok) {
    const message = data?.error || data?.message || res.statusText || 'Request failed'
    throw new ApiError(message, res.status, data?.code)
  }
  return data as T
}

export function post<T = any>(path: string, body?: any, token?: string): Promise<T> {
  return api<T>(path, {
    method: 'POST',
    body: body === undefined ? undefined : JSON.stringify(body),
    token,
  })
}

export function put<T = any>(path: string, body?: any): Promise<T> {
  return api<T>(path, { method: 'PUT', body: body === undefined ? undefined : JSON.stringify(body) })
}

export function del<T = any>(path: string): Promise<T> {
  return api<T>(path, { method: 'DELETE' })
}

export async function copyText(value: string): Promise<void> {
  // navigator.clipboard only exists in secure contexts. The dashboard is often
  // reached over plain HTTP on a LAN/tailnet, so keep a DOM fallback.
  if (
    typeof window !== 'undefined' &&
    window.isSecureContext &&
    navigator.clipboard?.writeText
  ) {
    try {
      await navigator.clipboard.writeText(value)
      return
    } catch {
      /* fall through to execCommand */
    }
  }

  if (typeof document === 'undefined') {
    throw new Error('Clipboard is unavailable')
  }

  const area = document.createElement('textarea')
  area.value = value
  area.setAttribute('readonly', '')
  area.style.position = 'fixed'
  area.style.top = '0'
  area.style.left = '-9999px'
  area.style.opacity = '0'
  document.body.appendChild(area)
  area.focus()
  area.select()
  area.setSelectionRange(0, value.length)

  let copied = false
  try {
    copied = document.execCommand('copy')
  } finally {
    document.body.removeChild(area)
  }
  if (!copied) {
    throw new Error('Copy failed')
  }
}


export function displayNumber(value?: string | null): string {
  if (!value) return '—'
  let next = value.trim()
  next = next.replace(/^sips?:/i, '')
  const at = next.indexOf('@')
  if (at >= 0) next = next.slice(0, at)
  return next || '—'
}

export function humanize(value?: string | null): string {
  if (!value) return ''
  const text = value.replaceAll('_', ' ').replaceAll('-', ' ')
  return text.charAt(0).toUpperCase() + text.slice(1)
}

export function formatDate(value?: string | null): string {
  if (!value) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString()
}

export function formatDateShort(value?: string | null): string {
  if (!value) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString(undefined, {
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
  })
}

export function formatUptime(seconds: number): string {
  const value = Math.max(0, seconds || 0)
  if (value < 60) return `${value}s`
  if (value < 3600) return `${Math.floor(value / 60)}m`
  if (value < 86400) return `${Math.floor(value / 3600)}h ${Math.floor((value % 3600) / 60)}m`
  return `${Math.floor(value / 86400)}d ${Math.floor((value % 86400) / 3600)}h`
}

export function formatRelative(value?: string | null): string {
  if (!value) return '—'
  const date = new Date(value)
  const diff = Date.now() - date.getTime()
  if (diff < 60_000) return 'just now'
  if (diff < 3_600_000) return `${Math.floor(diff / 60_000)}m ago`
  if (diff < 86_400_000) return `${Math.floor(diff / 3_600_000)}h ago`
  return `${Math.floor(diff / 86_400_000)}d ago`
}

export function duration(value?: number | null): string {
  const seconds = value || 0
  const m = Math.floor(seconds / 60)
  const s = seconds % 60
  return m > 0 ? `${m}m ${s}s` : `${s}s`
}

export type Session = {
  authenticated: boolean
  username?: string
  initialized: boolean
  setup_complete?: boolean
}

export type SetupState = {
  initialized: boolean
  setup_complete: boolean
  jio_configured: boolean
  expose: boolean
  expose_ready: boolean
  registration: string
  daemon_online: boolean
  engine?: string
}

export type SIPStatus = {
  online: boolean
  daemon?: string
  engine?: string
  engine_pid?: number
  desired?: string
  configured?: string
  registration?: string
  socket?: string
  last?: string
}

export type Address = {
  name: string
  family: string
  address: string
  is_up: boolean
  loopback: boolean
  source?: string
}

export type MediaCall = {
  sid: string
  direction: string
  from: string
  to: string
  state: string
}

export type Overview = {
  version: string
  uptime: number
  daemon: SIPStatus
  jio: {
    configured: boolean
    public_id?: string
    realm?: string
    proxy_host?: string
    hostname?: string
  }
  account_sid: string
  setup_complete: boolean
  expose: boolean
  desired_up: boolean
  media: {
    running: boolean
    listen: string
    active_calls?: MediaCall[]
  }
  addresses: Address[]
  sip_port: number
}

export type DashboardCall = {
  sid: string
  account_sid: string
  from: string
  to: string
  direction: string
  status: string
  error?: string
  created_at: string
  updated_at: string
  started_at?: string
  answered_at?: string
  ended_at?: string
  duration: number
  record: boolean
  url?: string
  twiml?: string
  stream_url?: string
  metadata?: Record<string, any>
}

export type CallEvent = {
  ID: number
  Time: string
  Kind: string
  CallSID: string
  Data: Record<string, any>
}

export type Recording = {
  ID: number
  SID: string
  CallSID: string
  AccountSID: string
  Path: string
  Duration: number
  CreatedAt: string
}

export type CallDetail = {
  call: DashboardCall
  events: CallEvent[]
  recordings: Recording[]
  media: { active: boolean; info?: Record<string, any> }
}

export type Account = {
  sid: string
  friendly_name: string
  auth_token: string
  status: string
  type: string
  date_created: string
  api_base: string
}

export type APIKey = {
  sid: string
  label: string
  account_sid: string
  scopes: string[]
  date_created: string
  last_used_at?: string
  revoked: boolean
  date_revoked?: string
}

export type MCPTool = {
  name: string
  title: string
  description: string
  read_only: boolean
  control_only: boolean
  enabled: boolean
}

export type MCPState = {
  enabled: boolean
  endpoint: string
  tools: MCPTool[]
}

export type Settings = {
  inbound_url: string
  inbound_stream_url: string
  outbound_url: string
  outbound_stream_url: string
  expose: boolean
  desired_up: boolean
  setup_complete: boolean
  router_ip: string
  hostname: string
  configured: boolean
  public_base_url: string
  public_base_url_override: string
  public_base_url_env: string
  admin_username: string
  public_id?: string
  realm?: string
}

export type NetworkInfo = {
  addresses: Address[]
  expose: boolean
  bind: string
  port: number
  local_user: string
  local_password: string
  local_realm: string
  transport: string
}

export type RoutingDirection = 'inbound' | 'outbound'
export type RouteMatchMode = 'any' | 'exact' | 'prefix' | 'regex'
export type RouteAction = 'fallback' | 'stream' | 'twiml_url' | 'inline_twiml' | 'forward' | 'softphone' | 'reject'

export type RoutingRule = {
  id: number
  direction: RoutingDirection
  name: string
  enabled: boolean
  priority: number
  from_mode: RouteMatchMode
  match_from: string
  to_mode: RouteMatchMode
  match_to: string
  action: RouteAction
  stream_url: string
  twiml_url: string
  inline_twiml: string
  reject_reason: string
  sip_uri: string
  created_at: string
  updated_at: string
}

export type RoutingDefault = {
  action: 'pass' | 'stream' | 'twiml_url' | 'softphone'
  url: string
  stream: string
}

export type RoutingConfig = {
  bypass: boolean
  default: RoutingDefault
  rules: RoutingRule[]
}

export type RoutingResponse = {
  inbound: RoutingConfig
  outbound: RoutingConfig
}

export type RoutingTestResult = {
  bypass: boolean
  matched: RoutingRule | null
  default: RoutingDefault
}

export type LogEntry = {
  time: string
  source: string
  level: string
  message: string
}
