import { useCallback, useEffect, useState } from 'react'
import {
  ChevronDown,
  ChevronUp,
  FlaskConical,
  Pencil,
  PhoneIncoming,
  PhoneOutgoing,
  Plus,
  Route as RouteIcon,
  Trash2,
} from 'lucide-react'
import {
  api,
  del,
  post,
  put,
  RoutingConfig,
  RoutingDefault,
  RoutingDirection,
  RoutingResponse,
  RoutingRule,
  RoutingTestResult,
  RouteMatchMode,
  RouteAction,
} from '../api'
import {
  Button,
  ConfirmDialog,
  EmptyState,
  Field,
  IconButton,
  Modal,
  Notice,
  PageHeader,
  Pill,
  Switch,
} from '../components/ui'

const directions: Record<
  RoutingDirection,
  { title: string; description: string; icon: typeof PhoneIncoming }
> = {
  inbound: {
    title: 'Inbound routing',
    description: 'Decide what happens when JioFiber delivers a call to Vani.',
    icon: PhoneIncoming,
  },
  outbound: {
    title: 'Outbound routing',
    description: 'Decide how API-originated calls are handled after they answer.',
    icon: PhoneOutgoing,
  },
}

const modeLabels: Record<RouteMatchMode, string> = {
  any: 'Any',
  exact: 'Is exactly',
  prefix: 'Starts with',
  regex: 'Matches regex',
}

const actionLabels: Record<RouteAction, string> = {
  fallback: 'Use default action',
  stream: 'Connect media stream',
  twiml_url: 'Fetch TwiML URL',
  inline_twiml: 'Inline TwiML',
  forward: 'Forward to SIP URI',
  softphone: 'Ring softphone',
  reject: 'Reject call',
}

function emptyRule(direction: RoutingDirection): RoutingRule {
  return {
    id: 0,
    direction,
    name: '',
    enabled: true,
    priority: 0,
    from_mode: 'any',
    match_from: '',
    to_mode: 'any',
    match_to: '',
    action: 'fallback',
    stream_url: '',
    twiml_url: '',
    inline_twiml: '',
    reject_reason: '',
    sip_uri: '',
    created_at: '',
    updated_at: '',
  }
}

function matchSummary(rule: RoutingRule) {
  const parts: string[] = []
  if (rule.from_mode !== 'any' && rule.match_from) {
    parts.push(`Caller ${modeVerb(rule.from_mode)} ${rule.match_from}`)
  }
  if (rule.to_mode !== 'any' && rule.match_to) {
    parts.push(`Dialed ${modeVerb(rule.to_mode)} ${rule.match_to}`)
  }
  return parts.length ? parts.join(' and ') : 'Any call'
}

function modeVerb(mode: RouteMatchMode) {
  switch (mode) {
    case 'exact':
      return 'is'
    case 'prefix':
      return 'starts with'
    case 'regex':
      return 'matches'
    default:
      return 'is any'
  }
}

function actionSummary(rule: RoutingRule) {
  switch (rule.action) {
    case 'stream':
      return `Stream ${rule.stream_url}`
    case 'twiml_url':
      return `TwiML URL ${rule.twiml_url}`
    case 'inline_twiml':
      return 'Inline TwiML'
    case 'forward':
      return `Forward ${rule.sip_uri}`
    case 'softphone':
      return 'Ring softphone'
    case 'reject':
      return `Reject (${rule.reject_reason || 'rejected'})`
    default:
      return 'Use default action'
  }
}

function defaultActionSummary(value: RoutingDefault) {
  switch (value.action) {
    case 'stream':
      return `Stream ${value.stream}`
    case 'twiml_url':
      return `TwiML URL ${value.url}`
    case 'softphone':
      return 'Ring softphone'
    default:
      return 'Pass (no routing)'
  }
}

function rulePayload(rule: RoutingRule) {
  return {
    name: rule.name,
    enabled: rule.enabled,
    from_mode: rule.from_mode,
    match_from: rule.match_from,
    to_mode: rule.to_mode,
    match_to: rule.match_to,
    action: rule.action,
    stream_url: rule.stream_url,
    twiml_url: rule.twiml_url,
    inline_twiml: rule.inline_twiml,
    reject_reason: rule.reject_reason,
    sip_uri: rule.sip_uri,
  }
}

export default function Routing({ direction }: { direction: RoutingDirection }) {
  const meta = directions[direction]
  const Icon = meta.icon

  const [config, setConfig] = useState<RoutingConfig | null>(null)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  const [defaultAction, setDefaultAction] = useState<RoutingDefault['action']>('pass')
  const [defaultURL, setDefaultURL] = useState('')
  const [defaultStream, setDefaultStream] = useState('')
  const [defaultSaving, setDefaultSaving] = useState(false)
  const [bypassBusy, setBypassBusy] = useState(false)

  const [ruleOpen, setRuleOpen] = useState(false)
  const [draft, setDraft] = useState<RoutingRule>(emptyRule(direction))
  const [ruleError, setRuleError] = useState('')
  const [ruleSaving, setRuleSaving] = useState(false)
  const [deleteRule, setDeleteRule] = useState<RoutingRule | null>(null)
  const [deleteBusy, setDeleteBusy] = useState(false)
  const [reorderBusy, setReorderBusy] = useState(false)

  const [testFrom, setTestFrom] = useState('')
  const [testTo, setTestTo] = useState('')
  const [testBusy, setTestBusy] = useState(false)
  const [testResult, setTestResult] = useState<RoutingTestResult | null>(null)

  const load = useCallback(async () => {
    try {
      const data = await api<RoutingResponse>('/api/routing')
      const next = data[direction]
      setConfig(next)
      setDefaultAction(next.default.action)
      setDefaultURL(next.default.url)
      setDefaultStream(next.default.stream)
      setError('')
    } catch (err: any) {
      setError(err.message || 'Could not load routing')
    }
  }, [direction])

  useEffect(() => {
    setConfig(null)
    setTestResult(null)
    load()
  }, [load])

  const defaultDirty =
    Boolean(config) &&
    (defaultAction !== config?.default.action ||
      defaultURL.trim() !== config?.default.url ||
      defaultStream.trim() !== config?.default.stream)

  const saveDefault = async (event: React.FormEvent) => {
    event.preventDefault()
    setDefaultSaving(true)
    setError('')
    setNotice('')
    try {
      await put(`/api/routing/${direction}/default`, {
        action: defaultAction,
        url: defaultURL.trim(),
        stream: defaultStream.trim(),
      })
      setNotice('Default action saved.')
      await load()
    } catch (err: any) {
      setError(err.message || 'Could not save the default action')
    } finally {
      setDefaultSaving(false)
    }
  }

  const toggleBypass = async (enabled: boolean) => {
    if (!config) return
    setBypassBusy(true)
    setError('')
    setNotice('')
    try {
      await put(`/api/routing/${direction}/bypass`, { bypass: !enabled })
      setNotice(enabled ? 'Routing rules enabled.' : 'Routing rules bypassed.')
      await load()
    } catch (err: any) {
      setError(err.message || 'Could not update routing state')
    } finally {
      setBypassBusy(false)
    }
  }

  const openCreate = () => {
    setDraft(emptyRule(direction))
    setRuleError('')
    setRuleOpen(true)
  }

  const openEdit = (rule: RoutingRule) => {
    setDraft({ ...rule })
    setRuleError('')
    setRuleOpen(true)
  }

  const validateDraft = () => {
    if (!draft.name.trim()) return 'Give the rule a name.'
    if (draft.from_mode !== 'any' && !draft.match_from.trim()) {
      return 'Enter a caller number or choose Any.'
    }
    if (draft.to_mode !== 'any' && !draft.match_to.trim()) {
      return 'Enter a dialed number or choose Any.'
    }
    if (draft.from_mode === 'regex') {
      try {
        new RegExp(draft.match_from)
      } catch {
        return 'Caller regex is invalid.'
      }
    }
    if (draft.to_mode === 'regex') {
      try {
        new RegExp(draft.match_to)
      } catch {
        return 'Dialed regex is invalid.'
      }
    }
    if (draft.action === 'stream' && !draft.stream_url.trim()) {
      return 'Enter a media stream URL.'
    }
    if (draft.action === 'twiml_url' && !draft.twiml_url.trim()) {
      return 'Enter a TwiML URL.'
    }
    if (draft.action === 'inline_twiml' && !draft.inline_twiml.trim()) {
      return 'Enter the inline TwiML.'
    }
    if (draft.action === 'forward' && !draft.sip_uri.trim()) {
      return 'Enter a SIP URI to forward to.'
    }
    return ''
  }

  const saveRule = async (event: React.FormEvent) => {
    event.preventDefault()
    const message = validateDraft()
    if (message) {
      setRuleError(message)
      return
    }
    setRuleSaving(true)
    setRuleError('')
    try {
      const body = rulePayload({
        ...draft,
        name: draft.name.trim(),
        match_from: draft.match_from.trim(),
        match_to: draft.match_to.trim(),
        stream_url: draft.stream_url.trim(),
        twiml_url: draft.twiml_url.trim(),
        inline_twiml: draft.inline_twiml,
        reject_reason: draft.reject_reason.trim(),
        sip_uri: draft.sip_uri.trim(),
      })
      if (draft.id > 0) {
        await put(`/api/routing/${direction}/rules/${draft.id}`, body)
        setNotice('Rule updated.')
      } else {
        await post(`/api/routing/${direction}/rules`, body)
        setNotice('Rule added.')
      }
      setRuleOpen(false)
      await load()
    } catch (err: any) {
      setRuleError(err.message || 'Could not save the rule')
    } finally {
      setRuleSaving(false)
    }
  }

  const toggleRule = async (rule: RoutingRule) => {
    setError('')
    try {
      await put(`/api/routing/${direction}/rules/${rule.id}`, {
        ...rulePayload(rule),
        enabled: !rule.enabled,
      })
      await load()
    } catch (err: any) {
      setError(err.message || 'Could not update the rule')
    }
  }

  const removeRule = async () => {
    if (!deleteRule) return
    setDeleteBusy(true)
    setError('')
    try {
      await del(`/api/routing/${direction}/rules/${deleteRule.id}`)
      setDeleteRule(null)
      setNotice('Rule deleted.')
      await load()
    } catch (err: any) {
      setError(err.message || 'Could not delete the rule')
    } finally {
      setDeleteBusy(false)
    }
  }

  const moveRule = async (index: number, delta: number) => {
    if (!config) return
    const next = [...config.rules]
    const target = index + delta
    if (target < 0 || target >= next.length) return
    ;[next[index], next[target]] = [next[target], next[index]]
    setConfig({ ...config, rules: next })
    setReorderBusy(true)
    setError('')
    try {
      await post(`/api/routing/${direction}/reorder`, { ids: next.map((rule) => rule.id) })
      await load()
    } catch (err: any) {
      setError(err.message || 'Could not reorder the rules')
      await load()
    } finally {
      setReorderBusy(false)
    }
  }

  const runTest = async () => {
    setTestBusy(true)
    setTestResult(null)
    setError('')
    try {
      const result = await post<RoutingTestResult>('/api/routing/test', {
        direction,
        from: testFrom,
        to: testTo,
      })
      setTestResult(result)
    } catch (err: any) {
      setError(err.message || 'Could not test routing')
    } finally {
      setTestBusy(false)
    }
  }

  if (!config) {
    return (
      <div className="page">
        <PageHeader title={meta.title} description={meta.description} />
        <div className="card">
          <div className="card-body stack-12">
            <div className="skeleton" style={{ width: '40%', height: 16 }} />
            <div className="skeleton" style={{ width: '66%' }} />
            <div className="skeleton" style={{ width: '55%' }} />
          </div>
        </div>
      </div>
    )
  }

  return (
    <div className="page">
      <PageHeader
        title={meta.title}
        description={meta.description}
        actions={
          <Button variant="primary" onClick={openCreate}>
            <Plus size={15} />
            Add rule
          </Button>
        }
      />

      {error ? <Notice tone="danger">{error}</Notice> : null}
      {notice ? <Notice tone="success">{notice}</Notice> : null}

      <section className="card routing-bypass">
        <div className="card-body row-8 between wrap">
          <div className="row-8">
            <Icon size={17} className="muted" />
            <div>
              <strong>Apply routing rules</strong>
              <p className="text-secondary small" style={{ marginTop: 2 }}>
                Routing is bypassed by default. Turn this on when you want Vani to evaluate the
                rules below.
                {direction === 'outbound'
                  ? ' Rules only apply when a Create Call request has no Twiml, Url, or StreamUrl.'
                  : ''}
              </p>
            </div>
          </div>
          <div className="row-8">
            {config.bypass && config.rules.length > 0 ? (
              <Pill tone="warning">Bypassed</Pill>
            ) : config.rules.length === 0 ? (
              <Pill tone="neutral">No rules</Pill>
            ) : (
              <Pill tone="success" dot>
                Active
              </Pill>
            )}
            <Switch
              checked={!config.bypass}
              onChange={toggleBypass}
              disabled={bypassBusy}
              label="Apply routing rules"
            />
          </div>
        </div>
      </section>

      <form className="card" onSubmit={saveDefault}>
        <div className="card-head">
          <div>
            <h2>If no rule matches</h2>
            <p>Fallback used after all rules have been checked.</p>
          </div>
          <RouteIcon size={16} className="muted" />
        </div>
        <div className="card-body stack-16">
          <div className="form-grid">
            <Field label="Action">
              <select
                value={defaultAction}
                onChange={(event) =>
                  setDefaultAction(event.target.value as RoutingDefault['action'])
                }
              >
                <option value="pass">Pass (no routing)</option>
                <option value="twiml_url">Fetch TwiML URL</option>
                <option value="stream">Connect media stream</option>
                {direction === 'inbound' ? (
                  <option value="softphone">Ring softphone</option>
                ) : null}
              </select>
            </Field>
            {defaultAction === 'twiml_url' ? (
              <Field label="TwiML URL" hint="Vani POSTs call details and executes the response.">
                <input
                  value={defaultURL}
                  onChange={(event) => setDefaultURL(event.target.value)}
                  placeholder="https://your-app.example/inbound"
                />
              </Field>
            ) : null}
            {defaultAction === 'stream' ? (
              <Field label="Media stream" hint="Vani opens this WebSocket for the call.">
                <input
                  value={defaultStream}
                  onChange={(event) => setDefaultStream(event.target.value)}
                  placeholder="wss://your-app.example/audio"
                />
              </Field>
            ) : null}
          </div>
          {defaultAction === 'softphone' ? (
            <p className="text-secondary small">
              Rings the currently registered softphone when no rule matches. No TwiML or media
              stream is started.
            </p>
          ) : null}
          <div className="form-actions">
            <Button
              type="submit"
              variant="primary"
              disabled={!defaultDirty}
              loading={defaultSaving}
            >
              {defaultSaving ? 'Saving…' : 'Save fallback'}
            </Button>
          </div>
        </div>
      </form>

      <section className="card">
        <div className="card-head">
          <div>
            <h2>Rules</h2>
            <p>Evaluated top to bottom. The first enabled match wins.</p>
          </div>
          <span className="muted small nowrap">
            {config.rules.length} {config.rules.length === 1 ? 'rule' : 'rules'}
          </span>
        </div>

        {config.rules.length === 0 ? (
          <EmptyState
            icon={<RouteIcon size={19} />}
            title="No routing rules"
            description="Calls use the fallback above until you add a rule."
            action={
              <Button variant="secondary" size="sm" onClick={openCreate}>
                <Plus size={14} />
                Add rule
              </Button>
            }
          />
        ) : (
          <div className="routing-rule-list">
            {config.rules.map((rule, index) => (
              <div className={`routing-rule${rule.enabled ? '' : ' is-disabled'}`} key={rule.id}>
                <span className="routing-priority">#{index + 1}</span>
                <div className="routing-rule-main">
                  <div className="routing-rule-title">
                    <strong>{rule.name}</strong>
                    <Pill tone={rule.enabled ? 'success' : 'neutral'}>
                      {rule.enabled ? 'Enabled' : 'Disabled'}
                    </Pill>
                  </div>
                  <div className="routing-rule-summary">
                    {matchSummary(rule)}
                    <span className="routing-arrow">→</span>
                    {actionSummary(rule)}
                  </div>
                </div>
                <div className="routing-rule-actions">
                  <Switch
                    checked={rule.enabled}
                    onChange={() => toggleRule(rule)}
                    label={`Enable ${rule.name}`}
                  />
                  <IconButton
                    label="Move rule up"
                    onClick={() => moveRule(index, -1)}
                    disabled={index === 0 || reorderBusy}
                  >
                    <ChevronUp size={16} />
                  </IconButton>
                  <IconButton
                    label="Move rule down"
                    onClick={() => moveRule(index, 1)}
                    disabled={index === config.rules.length - 1 || reorderBusy}
                  >
                    <ChevronDown size={16} />
                  </IconButton>
                  <IconButton label="Edit rule" onClick={() => openEdit(rule)}>
                    <Pencil size={15} />
                  </IconButton>
                  <IconButton label="Delete rule" onClick={() => setDeleteRule(rule)}>
                    <Trash2 size={15} />
                  </IconButton>
                </div>
              </div>
            ))}
          </div>
        )}
      </section>

      <section className="card">
        <div className="card-head">
          <div>
            <h2>Test routing</h2>
            <p>Check which rule would win without placing a call.</p>
          </div>
          <FlaskConical size={16} className="muted" />
        </div>
        <div className="card-body stack-16">
          <div className="routing-test-grid">
            <Field label="Caller number">
              <input
                value={testFrom}
                onChange={(event) => setTestFrom(event.target.value)}
                placeholder="+919876543210"
                inputMode="tel"
              />
            </Field>
            <Field label="Dialed number">
              <input
                value={testTo}
                onChange={(event) => setTestTo(event.target.value)}
                placeholder="+919876543210"
                inputMode="tel"
              />
            </Field>
            <div className="routing-test-action">
              <Button variant="secondary" onClick={runTest} loading={testBusy}>
                Test
              </Button>
            </div>
          </div>

          {testResult ? (
            <div className="routing-test-result">
              {testResult.bypass ? (
                <Notice tone="warning">
                  Routing is bypassed. No rule will run; the fallback action would be used.
                </Notice>
              ) : null}
              {testResult.matched ? (
                <Notice tone={testResult.bypass ? 'info' : 'success'}>
                  Matches <strong>{testResult.matched.name}</strong>:{' '}
                  {matchSummary(testResult.matched)} → {actionSummary(testResult.matched)}
                </Notice>
              ) : (
                <Notice tone="info">
                  No rule matched. Fallback: {defaultActionSummary(testResult.default)}.
                </Notice>
              )}
            </div>
          ) : null}
        </div>
      </section>

      <Modal
        open={ruleOpen}
        onClose={() => setRuleOpen(false)}
        title={draft.id > 0 ? 'Edit routing rule' : 'Add routing rule'}
        description="Rules can match the caller, the dialed number, or both."
        size="lg"
        footer={
          <>
            <Button variant="secondary" onClick={() => setRuleOpen(false)} disabled={ruleSaving}>
              Cancel
            </Button>
            <Button type="submit" form="routing-rule-form" variant="primary" loading={ruleSaving}>
              {ruleSaving ? 'Saving…' : 'Save rule'}
            </Button>
          </>
        }
      >
        <form id="routing-rule-form" className="stack-16" onSubmit={saveRule}>
          {ruleError ? <Notice tone="danger">{ruleError}</Notice> : null}

          <div className="row-8 between wrap">
            <Field label="Rule name" className="routing-name-field">
              <input
                value={draft.name}
                onChange={(event) => setDraft({ ...draft, name: event.target.value })}
                placeholder="VIP callers"
                autoFocus
              />
            </Field>
            <label className="routing-enabled">
              <span>Enabled</span>
              <Switch
                checked={draft.enabled}
                onChange={(enabled) => setDraft({ ...draft, enabled })}
                label="Rule enabled"
              />
            </label>
          </div>

          <div className="form-section">
            <span className="form-section-title">When</span>
            <Field label="Caller number" hint="Leave on Any to match every caller.">
              <div className="routing-condition-control">
                <select
                  value={draft.from_mode}
                  onChange={(event) =>
                    setDraft({
                      ...draft,
                      from_mode: event.target.value as RouteMatchMode,
                      match_from: event.target.value === 'any' ? '' : draft.match_from,
                    })
                  }
                >
                  {(Object.keys(modeLabels) as RouteMatchMode[]).map((mode) => (
                    <option value={mode} key={mode}>
                      {modeLabels[mode]}
                    </option>
                  ))}
                </select>
                <input
                  value={draft.match_from}
                  onChange={(event) => setDraft({ ...draft, match_from: event.target.value })}
                  disabled={draft.from_mode === 'any'}
                  placeholder="+9198"
                />
              </div>
            </Field>
            <Field label="Dialed number" hint="Leave on Any to match every destination.">
              <div className="routing-condition-control">
                <select
                  value={draft.to_mode}
                  onChange={(event) =>
                    setDraft({
                      ...draft,
                      to_mode: event.target.value as RouteMatchMode,
                      match_to: event.target.value === 'any' ? '' : draft.match_to,
                    })
                  }
                >
                  {(Object.keys(modeLabels) as RouteMatchMode[]).map((mode) => (
                    <option value={mode} key={mode}>
                      {modeLabels[mode]}
                    </option>
                  ))}
                </select>
                <input
                  value={draft.match_to}
                  onChange={(event) => setDraft({ ...draft, match_to: event.target.value })}
                  disabled={draft.to_mode === 'any'}
                  placeholder="+919876543210"
                />
              </div>
            </Field>
          </div>

          <div className="form-section">
            <span className="form-section-title">Then</span>
            <Field label="Action">
              <select
                value={draft.action}
                onChange={(event) =>
                  setDraft({ ...draft, action: event.target.value as RouteAction })
                }
              >
                {(Object.keys(actionLabels) as RouteAction[])
                  .filter(
                    (action) =>
                      (action !== 'forward' && action !== 'softphone') ||
                      direction === 'inbound',
                  )
                  .map((action) => (
                    <option value={action} key={action}>
                      {actionLabels[action]}
                    </option>
                  ))}
              </select>
            </Field>
            {draft.action === 'stream' ? (
              <Field label="Media stream URL">
                <input
                  value={draft.stream_url}
                  onChange={(event) => setDraft({ ...draft, stream_url: event.target.value })}
                  placeholder="wss://agent.example/audio"
                />
              </Field>
            ) : null}
            {draft.action === 'twiml_url' ? (
              <Field label="TwiML URL" hint="Vani POSTs call details and executes the response.">
                <input
                  value={draft.twiml_url}
                  onChange={(event) => setDraft({ ...draft, twiml_url: event.target.value })}
                  placeholder="https://your-app.example/inbound"
                />
              </Field>
            ) : null}
            {draft.action === 'inline_twiml' ? (
              <Field label="Inline TwiML">
                <textarea
                  rows={6}
                  value={draft.inline_twiml}
                  onChange={(event) => setDraft({ ...draft, inline_twiml: event.target.value })}
                  placeholder={'<Response>\n  <Say>Hello from Vani</Say>\n</Response>'}
                />
              </Field>
            ) : null}
            {draft.action === 'forward' ? (
              <Field
                label="SIP URI"
                hint="Vani dials this SIP server and bridges the call audio. Use a reachable LAN or tailnet address; the target must accept UDP INVITEs."
              >
                <input
                  value={draft.sip_uri}
                  onChange={(event) => setDraft({ ...draft, sip_uri: event.target.value })}
                  placeholder="sip:1001@192.168.29.20:5060"
                  spellCheck={false}
                />
              </Field>
            ) : null}
            {draft.action === 'reject' ? (
              <Field label="Reject reason" hint="Sent back to the caller or API client.">
                <input
                  value={draft.reject_reason}
                  onChange={(event) => setDraft({ ...draft, reject_reason: event.target.value })}
                  placeholder="rejected"
                />
              </Field>
            ) : null}
            {draft.action === 'softphone' ? (
              <p className="text-secondary small">
                Rings the currently registered softphone and bridges the call audio. No TwiML or
                media stream is started.
              </p>
            ) : null}
            {draft.action === 'fallback' ? (
              <p className="text-secondary small">
                This rule uses the fallback action configured above.
              </p>
            ) : null}
          </div>
        </form>
      </Modal>

      <ConfirmDialog
        open={Boolean(deleteRule)}
        onClose={() => setDeleteRule(null)}
        onConfirm={removeRule}
        title="Delete this rule?"
        description={
          <>
            <strong>{deleteRule?.name}</strong> will be removed. Calls will continue to the next
            matching rule.
          </>
        }
        confirmLabel="Delete rule"
        busy={deleteBusy}
      />
    </div>
  )
}
