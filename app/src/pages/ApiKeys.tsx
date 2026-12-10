import { useCallback, useEffect, useState } from 'react'
import { BookOpen, Eye, EyeOff, KeyRound, Pencil, Plus, ShieldCheck, Trash2 } from 'lucide-react'
import { Account, api, APIKey, del, formatDate, post, put } from '../api'
import {
  Button,
  ConfirmDialog,
  CopyButton,
  EmptyState,
  Field,
  Modal,
  Notice,
  PageHeader,
  Pill,
} from '../components/ui'

const scopeOptions = [
  { id: 'api', label: 'REST API', hint: 'Twilio-compatible calls and account endpoints.' },
  { id: 'mcp', label: 'MCP', hint: 'MCP read tools and call inspection.' },
  {
    id: 'control',
    label: 'Control',
    hint: 'Call control and routing writes. Enables MCP automatically.',
  },
]

function scopeLabel(scope: string) {
  return scopeOptions.find((option) => option.id === scope)?.label || scope
}

export default function ApiKeys() {
  const [account, setAccount] = useState<Account | null>(null)
  const [keys, setKeys] = useState<APIKey[]>([])
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [showToken, setShowToken] = useState(false)
  const [createOpen, setCreateOpen] = useState(false)
  const [createLabel, setCreateLabel] = useState('')
  const [createScopes, setCreateScopes] = useState<string[]>(['api'])
  const [createError, setCreateError] = useState('')
  const [createBusy, setCreateBusy] = useState(false)
  const [newKey, setNewKey] = useState<{ sid: string; secret: string; label: string; scopes: string[] } | null>(null)
  const [editKey, setEditKey] = useState<APIKey | null>(null)
  const [editLabel, setEditLabel] = useState('')
  const [editScopes, setEditScopes] = useState<string[]>([])
  const [editError, setEditError] = useState('')
  const [editBusy, setEditBusy] = useState(false)
  const [revokeSID, setRevokeSID] = useState('')
  const [revokeBusy, setRevokeBusy] = useState(false)

  const load = useCallback(async () => {
    try {
      const [acct, keyData] = await Promise.all([
        api<Account>('/api/account'),
        api<{ keys: APIKey[] }>('/api/keys'),
      ])
      setAccount(acct)
      setKeys(keyData.keys || [])
      setError('')
    } catch (err: any) {
      setError(err.message || 'Could not load API credentials')
    }
  }, [])

  useEffect(() => {
    load()
  }, [load])

  const createKey = async (event: React.FormEvent) => {
    event.preventDefault()
    setCreateBusy(true)
    setCreateError('')
    try {
      const created = await post<{ sid: string; secret: string; label: string; scopes: string[] }>('/api/keys', {
        label: createLabel || 'API key',
        scopes: createScopes,
      })
      setNewKey(created)
      setCreateOpen(false)
      setCreateLabel('')
      setCreateScopes(['api'])
      setNotice('')
      await load()
    } catch (err: any) {
      setCreateError(err.message || 'Could not create the API key')
    } finally {
      setCreateBusy(false)
    }
  }

  const openEdit = (key: APIKey) => {
    setEditKey(key)
    setEditLabel(key.label)
    setEditScopes(key.scopes?.length ? key.scopes : ['api'])
    setEditError('')
  }

  const updateKey = async (event: React.FormEvent) => {
    event.preventDefault()
    if (!editKey) return
    setEditBusy(true)
    setEditError('')
    try {
      await put(`/api/keys/${editKey.sid}`, {
        label: editLabel || 'API key',
        scopes: editScopes,
      })
      setEditKey(null)
      setNotice('API key scopes updated.')
      await load()
    } catch (err: any) {
      setEditError(err.message || 'Could not update the API key')
    } finally {
      setEditBusy(false)
    }
  }

  const toggleScope = (
    scope: string,
    checked: boolean,
    scopes: string[],
    setScopes: (value: string[]) => void,
  ) => {
    let next = checked ? [...scopes, scope] : scopes.filter((item) => item !== scope)
    if (scope === 'control' && checked && !next.includes('mcp')) next = [...next, 'mcp']
    if (scope === 'mcp' && !checked) next = next.filter((item) => item !== 'control')
    setScopes(Array.from(new Set(next)))
  }

  const revoke = async () => {
    setRevokeBusy(true)
    try {
      await del(`/api/keys/${revokeSID}`)
      setRevokeSID('')
      setNotice('API key revoked.')
      await load()
    } catch (err: any) {
      setError(err.message || 'Could not revoke the API key')
    } finally {
      setRevokeBusy(false)
    }
  }

  if (!account) {
    return (
      <div className="page">
        <PageHeader title="API keys" description="Authenticate Twilio-compatible requests." />
        <div className="card">
          <div className="card-body stack-12">
            <div className="skeleton" style={{ width: '40%', height: 16 }} />
            <div className="skeleton" style={{ width: '62%' }} />
          </div>
        </div>
      </div>
    )
  }

  const base = window.location.origin
  const apiBase = `${base}${account.api_base}`
  const callURL = `${apiBase}/Accounts/${account.sid}/Calls.json`
  const curl = `curl -X POST ${callURL} \\
  -u "${account.sid}:$AUTH_TOKEN" \\
  --data-urlencode "To=+919876543210" \\
  --data-urlencode "From=+919876543210" \\
  --data-urlencode 'Twiml=<Response><Connect><Stream url="wss://example.com/audio" /></Connect></Response>'`

  return (
    <div className="page">
      <PageHeader
        title="API keys"
        description="Use Twilio-style HTTP Basic auth with the account SID or a scoped API key."
        actions={
          <>
            <a
              className="btn btn--secondary"
              href="https://vani.shivzee.in/docs/"
              target="_blank"
              rel="noreferrer noopener"
            >
              <BookOpen size={15} />
              Docs
            </a>
            <Button variant="primary" onClick={() => setCreateOpen(true)}>
              <Plus size={15} />
              Create key
            </Button>
          </>
        }
      />

      {error ? <Notice tone="danger">{error}</Notice> : null}
      {notice ? <Notice tone="success">{notice}</Notice> : null}

      {newKey ? (
        <div className="key-callout">
          <div>
            <h3>New API key created</h3>
            <p className="text-secondary small">Copy the secret now. It is shown only once.</p>
            <div className="key-secret">
              <span className="text-secondary">Secret</span>
              <code>{newKey.secret}</code>
              <CopyButton value={newKey.secret} label="Copy" />
            </div>
            <div className="row-8" style={{ marginTop: 8 }}>
              {newKey.scopes?.map((scope) => (
                <Pill key={scope} tone="neutral">
                  {scopeLabel(scope)}
                </Pill>
              ))}
            </div>
          </div>
          <button type="button" className="link-btn" onClick={() => setNewKey(null)}>
            Dismiss
          </button>
        </div>
      ) : null}

      <div className="keys-overview">
        <section className="card">
          <div className="card-head">
            <div>
              <h2>Account credentials</h2>
              <p>
                Primary credentials for the Twilio-compatible API. Created{' '}
                {formatDate(account.date_created)}.
              </p>
            </div>
          </div>
          <div className="card-body credential-form">
            <Field label="Account SID">
              <div className="credential-input">
                <input readOnly value={account.sid} aria-label="Account SID" spellCheck={false} />
                <div className="credential-input-actions">
                  <CopyButton value={account.sid} label="Copy" />
                </div>
              </div>
            </Field>
            <Field label="Auth token">
              <div className="credential-input credential-input--secret">
                <input
                  readOnly
                  value={showToken ? account.auth_token : '••••••••••••••••••••••••'}
                  aria-label="Auth token"
                  spellCheck={false}
                />
                <div className="credential-input-actions">
                  <button
                    type="button"
                    className="icon-btn"
                    aria-label={showToken ? 'Hide auth token' : 'Show auth token'}
                    onClick={() => setShowToken((value) => !value)}
                  >
                    {showToken ? <EyeOff size={14} /> : <Eye size={14} />}
                  </button>
                  <CopyButton value={account.auth_token} label="Copy" />
                </div>
              </div>
            </Field>
            <Field label="API base">
              <div className="credential-input">
                <input readOnly value={apiBase} aria-label="API base URL" spellCheck={false} />
                <div className="credential-input-actions">
                  <CopyButton value={apiBase} label="Copy" />
                </div>
              </div>
            </Field>
          </div>
        </section>

        <section className="card">
          <div className="card-head card-head--quickstart">
            <div>
              <h2>Quick start</h2>
              <p>Place a call with the Twilio-compatible REST API.</p>
            </div>
            <div className="row-8">
              <CopyButton value={curl} label="Copy" />
            </div>
          </div>
          <div className="card-body">
            <pre className="code-block code-block--tinted">
              <span className="tok-command">curl</span> <span className="tok-flag">-X</span>{' '}
              <span className="tok-method">POST</span> <span className="tok-url">{callURL}</span>{' '}
              <span className="tok-punct">\</span>
              {'\n  '}
              <span className="tok-flag">-u</span>{' '}
              <span className="tok-string">"{account.sid}:</span>
              <span className="tok-var">$AUTH_TOKEN</span>
              <span className="tok-string">"</span> <span className="tok-punct">\</span>
              {'\n  '}
              <span className="tok-flag">--data-urlencode</span>{' '}
              <span className="tok-string">"To=+919876543210"</span>{' '}
              <span className="tok-punct">\</span>
              {'\n  '}
              <span className="tok-flag">--data-urlencode</span>{' '}
              <span className="tok-string">"From=+919876543210"</span>{' '}
              <span className="tok-punct">\</span>
              {'\n  '}
              <span className="tok-flag">--data-urlencode</span>{' '}
              <span className="tok-string">'Twiml=</span>
              <span className="tok-xml">{'<Response><Connect><Stream'}</span>{' '}
              <span className="tok-attr">url=</span>
              <span className="tok-url">{'"wss://example.com/audio"'}</span>{' '}
              <span className="tok-xml">{'/>'}</span>
              <span className="tok-xml">{'</Connect></Response>'}</span>
              <span className="tok-string">'</span>
            </pre>
            <p className="text-secondary small" style={{ marginTop: 10 }}>
              Replace <code>$AUTH_TOKEN</code> with the account auth token or an API key secret.
              Requests use HTTP Basic auth.
            </p>
          </div>
        </section>
      </div>

      <section className="card">
        <div className="card-head">
          <div>
            <h2>Keys</h2>
            <p>Use a separate key for each integration so you can revoke access independently.</p>
          </div>
          <span className="muted small nowrap">
            {keys.filter((key) => !key.revoked).length} active
          </span>
        </div>
        {keys.length === 0 ? (
          <EmptyState
            icon={<KeyRound size={19} />}
            title="No API keys yet"
            description="Create one key per application. The secret is shown only once."
            action={
              <Button variant="secondary" size="sm" onClick={() => setCreateOpen(true)}>
                <Plus size={14} />
                Create key
              </Button>
            }
          />
        ) : (
          <div className="table-wrap">
            <table className="table table--keys">
              <thead>
                <tr>
                  <th>Label</th>
                  <th>SID</th>
                  <th>Scopes</th>
                  <th>Created</th>
                  <th>Last used</th>
                  <th>Status</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {keys.map((key) => (
                  <tr key={key.sid}>
                    <td className="cell-primary">{key.label}</td>
                    <td className="cell-mono">{key.sid}</td>
                    <td>
                      <div className="row-8 wrap">
                        {(key.scopes?.length ? key.scopes : ['api']).map((scope) => (
                          <Pill key={scope} tone="neutral">
                            {scopeLabel(scope)}
                          </Pill>
                        ))}
                      </div>
                    </td>
                    <td className="muted">{formatDate(key.date_created)}</td>
                    <td className="muted">
                      {key.last_used_at ? formatDate(key.last_used_at) : 'Never'}
                    </td>
                    <td>
                      <Pill tone={key.revoked ? 'neutral' : 'success'} dot>
                        {key.revoked ? 'Revoked' : 'Active'}
                      </Pill>
                    </td>
                    <td className="right">
                      {!key.revoked ? (
                        <div className="row-8">
                          <button type="button" className="link-btn" onClick={() => openEdit(key)}>
                            <Pencil size={13} />
                            Edit
                          </button>
                          <button
                            type="button"
                            className="link-btn danger"
                            onClick={() => setRevokeSID(key.sid)}
                          >
                            <Trash2 size={13} />
                            Revoke
                          </button>
                        </div>
                      ) : null}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            <div className="key-mobile-list">
              {keys.map((key) => (
                <div className="key-mobile-item" key={key.sid}>
                  <div className="row-8 between">
                    <strong>{key.label}</strong>
                    <Pill tone={key.revoked ? 'neutral' : 'success'} dot>
                      {key.revoked ? 'Revoked' : 'Active'}
                    </Pill>
                  </div>
                  <div className="mono small key-mobile-sid">{key.sid}</div>
                  <div className="row-8 wrap">
                    {(key.scopes?.length ? key.scopes : ['api']).map((scope) => (
                      <Pill key={scope} tone="neutral">
                        {scopeLabel(scope)}
                      </Pill>
                    ))}
                  </div>
                  <div className="row-8 between">
                    <span className="muted small">
                      Created {formatDate(key.date_created)}
                      {key.last_used_at
                        ? ` · used ${formatDate(key.last_used_at)}`
                        : ' · never used'}
                    </span>
                    {!key.revoked ? (
                      <div className="row-8">
                        <button type="button" className="link-btn" onClick={() => openEdit(key)}>
                          Edit
                        </button>
                        <button
                          type="button"
                          className="link-btn danger"
                          onClick={() => setRevokeSID(key.sid)}
                        >
                          Revoke
                        </button>
                      </div>
                    ) : null}
                  </div>
                </div>
              ))}
            </div>
          </div>
        )}
      </section>

      <Modal
        open={createOpen}
        onClose={() => {
          setCreateOpen(false)
          setCreateError('')
        }}
        title="Create an API key"
        description="Give the key a name so you can recognize the integration later."
        size="sm"
        footer={
          <>
            <Button
              variant="secondary"
              onClick={() => {
                setCreateOpen(false)
                setCreateError('')
              }}
              disabled={createBusy}
            >
              Cancel
            </Button>
            <Button variant="primary" type="submit" form="create-key-form" loading={createBusy}>
              {createBusy ? 'Creating…' : 'Create key'}
            </Button>
          </>
        }
      >
        <form id="create-key-form" className="stack-16" onSubmit={createKey}>
          {createError ? <Notice tone="danger">{createError}</Notice> : null}
          <Field label="Label" hint="For example: production-agent or staging.">
            <input
              value={createLabel}
              onChange={(event) => setCreateLabel(event.target.value)}
              placeholder="API key"
              autoFocus
            />
          </Field>
          <Field label="Scopes" hint="Control enables call and routing writes, and includes MCP.">
            <div className="stack-8">
              {scopeOptions.map((option) => (
                <label className="checkbox" key={option.id}>
                  <input
                    type="checkbox"
                    checked={createScopes.includes(option.id)}
                    onChange={(event) =>
                      toggleScope(option.id, event.target.checked, createScopes, setCreateScopes)
                    }
                  />
                  <span>
                    <strong>{option.label}</strong>
                    <span className="muted small"> — {option.hint}</span>
                  </span>
                </label>
              ))}
            </div>
          </Field>
          <div className="subtle-panel row-8">
            <ShieldCheck size={16} className="text-secondary" />
            <span className="small text-secondary">
              The secret is shown once. Store it in your application’s secret manager.
            </span>
          </div>
        </form>
      </Modal>

      <Modal
        open={Boolean(editKey)}
        onClose={() => {
          setEditKey(null)
          setEditError('')
        }}
        title="Edit API key scopes"
        description="Update the label or scopes without rotating the secret."
        size="sm"
        footer={
          <>
            <Button
              variant="secondary"
              onClick={() => {
                setEditKey(null)
                setEditError('')
              }}
              disabled={editBusy}
            >
              Cancel
            </Button>
            <Button variant="primary" type="submit" form="edit-key-form" loading={editBusy}>
              {editBusy ? 'Saving…' : 'Save changes'}
            </Button>
          </>
        }
      >
        <form id="edit-key-form" className="stack-16" onSubmit={updateKey}>
          {editError ? <Notice tone="danger">{editError}</Notice> : null}
          <Field label="Label">
            <input
              value={editLabel}
              onChange={(event) => setEditLabel(event.target.value)}
              placeholder="API key"
              autoFocus
            />
          </Field>
          <Field label="Scopes" hint="Control enables call and routing writes, and includes MCP.">
            <div className="stack-8">
              {scopeOptions.map((option) => (
                <label className="checkbox" key={option.id}>
                  <input
                    type="checkbox"
                    checked={editScopes.includes(option.id)}
                    onChange={(event) =>
                      toggleScope(option.id, event.target.checked, editScopes, setEditScopes)
                    }
                  />
                  <span>
                    <strong>{option.label}</strong>
                    <span className="muted small"> — {option.hint}</span>
                  </span>
                </label>
              ))}
            </div>
          </Field>
        </form>
      </Modal>

      <ConfirmDialog
        open={Boolean(revokeSID)}
        onClose={() => setRevokeSID('')}
        onConfirm={revoke}
        title="Revoke this API key?"
        description={
          <>
            Requests using <code>{revokeSID}</code> will fail immediately. This cannot be undone.
          </>
        }
        confirmLabel="Revoke key"
        busy={revokeBusy}
      />
    </div>
  )
}
