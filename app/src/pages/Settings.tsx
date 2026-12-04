import { useCallback, useEffect, useRef, useState } from 'react'
import {
  ArrowLeft,
  Check,
  CircleAlert,
  KeyRound,
  RefreshCw,
  ShieldCheck,
  TriangleAlert,
} from 'lucide-react'
import { api, post, put, Settings } from '../api'
import OtpInput from '../components/OtpInput'
import { Button, ConfirmDialog, Field, Modal, Notice, PageHeader, Pill } from '../components/ui'

type ReauthStage = 'form' | 'otp' | 'done'
type SettingsTab = 'general' | 'jio' | 'runtime'

const tabs: Array<{ id: SettingsTab; label: string }> = [
  { id: 'general', label: 'General' },
  { id: 'jio', label: 'Jio line' },
  { id: 'runtime', label: 'Runtime' },
]

export default function SettingsPage() {
  const [settings, setSettings] = useState<Settings | null>(null)
  const [tab, setTab] = useState<SettingsTab>('general')
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  const [username, setUsername] = useState('')
  const [currentPassword, setCurrentPassword] = useState('')
  const [newPassword, setNewPassword] = useState('')
  const [confirmPassword, setConfirmPassword] = useState('')
  const [accountSaving, setAccountSaving] = useState(false)

  const [publicBaseURL, setPublicBaseURL] = useState('')
  const [runtimeSaving, setRuntimeSaving] = useState(false)

  const [reauthOpen, setReauthOpen] = useState(false)
  const [reauthStage, setReauthStage] = useState<ReauthStage>('form')
  const [routerIP, setRouterIP] = useState('192.168.29.1')
  const [hostname, setHostname] = useState('JioVani')
  const [otpSession, setOtpSession] = useState('')
  const [otp, setOtp] = useState('')
  const [otpError, setOtpError] = useState('')
  const [reauthError, setReauthError] = useState('')
  const [reauthBusy, setReauthBusy] = useState(false)
  const [resendIn, setResendIn] = useState(0)
  const lastSubmitted = useRef('')

  const [resetOpen, setResetOpen] = useState(false)
  const [resetBusy, setResetBusy] = useState(false)

  const load = useCallback(async () => {
    try {
      const data = await api<Settings>('/api/settings')
      setSettings(data)
      setUsername((current) => current || data.admin_username || '')
      setPublicBaseURL(data.public_base_url_override ?? '')
      setRouterIP(data.router_ip || '192.168.29.1')
      setHostname(data.hostname || 'JioVani')
      setError('')
    } catch (err: any) {
      setError(err.message || 'Could not load settings')
    }
  }, [])

  useEffect(() => {
    load()
  }, [load])

  const runtimeDirty =
    Boolean(settings) && publicBaseURL.trim() !== (settings?.public_base_url_override ?? '')

  useEffect(() => {
    if (resendIn <= 0) return
    const timer = window.setTimeout(() => setResendIn((value) => value - 1), 1000)
    return () => window.clearTimeout(timer)
  }, [resendIn])

  const saveAccount = async (event: React.FormEvent) => {
    event.preventDefault()
    setError('')
    setNotice('')
    if (!username.trim()) {
      setError('Username is required')
      return
    }
    if (!currentPassword) {
      setError('Enter your current password to save account changes')
      return
    }
    if (newPassword && newPassword.length < 8) {
      setError('The new password must be at least 8 characters')
      return
    }
    if (newPassword !== confirmPassword) {
      setError('The new passwords do not match')
      return
    }
    if (settings && username.trim() === settings.admin_username && !newPassword) {
      setError('No changes to save')
      return
    }

    setAccountSaving(true)
    try {
      const result = await put<{
        ok: boolean
        username: string
        username_changed: boolean
        password_changed: boolean
      }>('/api/settings/account', {
        username: username.trim(),
        current_password: currentPassword,
        new_password: newPassword,
      })
      setCurrentPassword('')
      setNewPassword('')
      setConfirmPassword('')
      if (result.username_changed) {
        setNotice('Account updated. Reloading the dashboard…')
        window.setTimeout(() => window.location.reload(), 700)
      } else {
        setNotice(result.password_changed ? 'Admin password updated.' : 'Account updated.')
        await load()
      }
    } catch (err: any) {
      setError(err.message || 'Could not update the admin account')
    } finally {
      setAccountSaving(false)
    }
  }

  const saveRuntime = async (event: React.FormEvent) => {
    event.preventDefault()
    setRuntimeSaving(true)
    setError('')
    setNotice('')
    try {
      await put('/api/settings', { public_base_url: publicBaseURL.trim() })
      setNotice('Runtime settings saved.')
      await load()
    } catch (err: any) {
      setError(err.message || 'Could not save runtime settings')
    } finally {
      setRuntimeSaving(false)
    }
  }

  const openReauth = () => {
    setReauthOpen(true)
    setReauthStage('form')
    setOtpSession('')
    setOtp('')
    setOtpError('')
    setReauthError('')
    setResendIn(0)
    lastSubmitted.current = ''
  }

  const requestOTP = async () => {
    setReauthBusy(true)
    setReauthError('')
    setOtpError('')
    try {
      const res = await post<{ session_id: string }>('/api/jio/reauth/request', {
        router_ip: routerIP,
        hostname,
      })
      setOtpSession(res.session_id)
      setOtp('')
      lastSubmitted.current = ''
      setResendIn(30)
      setReauthStage('otp')
    } catch (err: any) {
      setReauthError(err.message || 'Could not request a code')
    } finally {
      setReauthBusy(false)
    }
  }

  const verifyOTP = async (code: string) => {
    if (code.length !== 5 || reauthBusy) return
    setReauthBusy(true)
    setOtpError('')
    try {
      await post('/api/jio/reauth/verify', { session_id: otpSession, otp: code })
      setReauthStage('done')
      setNotice('Jio credentials refreshed. The SIP engine is reloading.')
      await load()
    } catch (err: any) {
      setOtpError(err.message || 'The code could not be verified')
    } finally {
      setReauthBusy(false)
    }
  }

  const reset = async () => {
    setResetBusy(true)
    try {
      await post('/api/jio/reset', { confirm: 'RESET' })
      setResetOpen(false)
      window.setTimeout(() => window.location.reload(), 500)
    } catch (err: any) {
      setError(err.message || 'Could not reset the Jio bridge')
      setResetOpen(false)
    } finally {
      setResetBusy(false)
    }
  }

  if (!settings) {
    return (
      <div className="page">
        <PageHeader title="Settings" description="Account, Jio line, and runtime." />
        <div className="card">
          <div className="card-body stack-12">
            <div className="skeleton" style={{ width: '40%', height: 16 }} />
            <div className="skeleton" style={{ width: '64%' }} />
            <div className="skeleton" style={{ width: '52%' }} />
          </div>
        </div>
      </div>
    )
  }

  return (
    <div className="page">
      <PageHeader
        title="Settings"
        description="Manage the admin account, the Jio line, and runtime settings."
      />

      {error ? <Notice tone="danger">{error}</Notice> : null}
      {notice ? <Notice tone="success">{notice}</Notice> : null}

      <div className="tabs settings-tabs" role="tablist" aria-label="Settings sections">
        {tabs.map((item) => (
          <button
            key={item.id}
            type="button"
            role="tab"
            aria-selected={tab === item.id}
            className={`tab${tab === item.id ? ' is-active' : ''}`}
            onClick={() => setTab(item.id)}
          >
            {item.label}
          </button>
        ))}
      </div>

      {tab === 'general' ? (
        <section className="card">
          <div className="card-head">
            <div>
              <h2>Admin account</h2>
              <p>Dashboard sign-in only. This is not the Jio SIP credential.</p>
            </div>
            <Pill tone="neutral">{settings.admin_username}</Pill>
          </div>
          <form className="card-body stack-16" onSubmit={saveAccount}>
            <div className="form-grid">
              <Field label="Username">
                <input
                  value={username}
                  onChange={(event) => setUsername(event.target.value)}
                  autoComplete="username"
                  spellCheck={false}
                />
              </Field>
              <Field
                label="Current password"
                hint="Required before any account change can be saved."
              >
                <input
                  type="password"
                  value={currentPassword}
                  onChange={(event) => setCurrentPassword(event.target.value)}
                  autoComplete="current-password"
                />
              </Field>
            </div>
            <div className="form-grid">
              <Field label="New password" hint="Leave blank to keep the current password.">
                <input
                  type="password"
                  value={newPassword}
                  onChange={(event) => setNewPassword(event.target.value)}
                  autoComplete="new-password"
                />
              </Field>
              <Field label="Confirm new password">
                <input
                  type="password"
                  value={confirmPassword}
                  onChange={(event) => setConfirmPassword(event.target.value)}
                  autoComplete="new-password"
                />
              </Field>
            </div>
            <div className="form-actions">
              <Button type="submit" variant="primary" loading={accountSaving}>
                {accountSaving ? 'Saving…' : 'Save account'}
              </Button>
            </div>
          </form>
        </section>
      ) : null}

      {tab === 'jio' ? (
        <div className="stack-16">
          <section className="card">
            <div className="card-head">
              <div>
                <h2>Jio bridge</h2>
                <p>The registered JioFiber line and device identity.</p>
              </div>
              <Pill tone={settings.configured ? 'success' : 'danger'} dot>
                {settings.configured ? 'Configured' : 'Not configured'}
              </Pill>
            </div>
            <div className="card-body">
              <div className="meta-list">
                <div className="meta-row">
                  <span className="meta-label">Public identity</span>
                  <span className="meta-value mono">{settings.public_id || '—'}</span>
                </div>
                <div className="meta-row">
                  <span className="meta-label">Realm</span>
                  <span className="meta-value mono">{settings.realm || '—'}</span>
                </div>
                <div className="meta-row">
                  <span className="meta-label">Router</span>
                  <span className="meta-value mono">{settings.router_ip || '—'}</span>
                </div>
                <div className="meta-row">
                  <span className="meta-label">Device name</span>
                  <span className="meta-value mono">{settings.hostname || '—'}</span>
                </div>
                <div className="meta-row">
                  <span className="meta-label">Desired state</span>
                  <span className="meta-value">{settings.desired_up ? 'Running' : 'Stopped'}</span>
                </div>
              </div>
              <div className="form-actions">
                <Button variant="secondary" onClick={openReauth}>
                  <RefreshCw size={14} />
                  Re-authenticate with OTP
                </Button>
              </div>
            </div>
          </section>

          <section className="card danger-card">
            <div className="card-head">
              <div>
                <h2>Reset Jio bridge</h2>
                <p>Remove the Jio credentials and stop the engine.</p>
              </div>
              <TriangleAlert size={16} className="text-danger" />
            </div>
            <div className="card-body">
              <p className="text-secondary small">
                The admin account, API keys, softphone credentials, and call history are kept. You
                will need the Jio OTP flow to reconnect the line.
              </p>
              <div className="form-actions">
                <Button variant="danger" onClick={() => setResetOpen(true)}>
                  Reset Jio bridge
                </Button>
              </div>
            </div>
          </section>
        </div>
      ) : null}

      {tab === 'runtime' ? (
        <section className="card">
          <div className="card-head">
            <div>
              <h2>Runtime</h2>
              <p>How this instance presents itself to integrations.</p>
            </div>
            <KeyRound size={16} className="muted" />
          </div>
          <form className="card-body stack-16" onSubmit={saveRuntime}>
            <Field
              label="Public base URL"
              hint={`Leave blank to use VANI_PUBLIC_BASE_URL (currently ${
                settings.public_base_url_env || 'not set'
              }).`}
            >
              <input
                value={publicBaseURL}
                onChange={(event) => setPublicBaseURL(event.target.value)}
                placeholder="https://vani.example.com"
                inputMode="url"
                spellCheck={false}
              />
            </Field>
            <div className="meta-list">
              <div className="meta-row">
                <span className="meta-label">Effective base URL</span>
                <span className="meta-value mono">{settings.public_base_url || '—'}</span>
              </div>
              <div className="meta-row">
                <span className="meta-label">Setup complete</span>
                <span className="meta-value">{settings.setup_complete ? 'Yes' : 'No'}</span>
              </div>
              <div className="meta-row">
                <span className="meta-label">SIP exposure</span>
                <span className="meta-value">
                  {settings.expose ? 'Softphones enabled' : 'Loopback only'}
                </span>
              </div>
            </div>
            <div className="form-actions">
              <Button
                type="submit"
                variant="primary"
                disabled={!runtimeDirty}
                loading={runtimeSaving}
              >
                {runtimeSaving ? 'Saving…' : 'Save runtime'}
              </Button>
            </div>
          </form>
        </section>
      ) : null}

      <Modal
        open={reauthOpen}
        onClose={() => setReauthOpen(false)}
        title="Re-authenticate JioFiber"
        description="Jio occasionally invalidates the line credentials. Run the OTP flow again to refresh them."
        size="md"
        footer={
          reauthStage === 'form' ? (
            <>
              <Button
                variant="secondary"
                onClick={() => setReauthOpen(false)}
                disabled={reauthBusy}
              >
                Cancel
              </Button>
              <Button variant="primary" onClick={requestOTP} loading={reauthBusy}>
                {reauthBusy ? 'Requesting…' : 'Send code'}
              </Button>
            </>
          ) : reauthStage === 'otp' ? (
            <>
              <Button
                variant="secondary"
                onClick={() => setReauthStage('form')}
                disabled={reauthBusy}
              >
                <ArrowLeft size={14} />
                Back
              </Button>
              <Button
                variant="primary"
                onClick={() => verifyOTP(otp)}
                disabled={otp.length !== 5}
                loading={reauthBusy}
              >
                {reauthBusy ? 'Verifying…' : 'Verify'}
              </Button>
            </>
          ) : (
            <Button variant="primary" onClick={() => setReauthOpen(false)}>
              Done
            </Button>
          )
        }
      >
        {reauthError ? <Notice tone="danger">{reauthError}</Notice> : null}

        {reauthStage === 'form' ? (
          <div className="stack-16">
            <Field label="Jio router address" hint="Usually 192.168.29.1.">
              <input
                value={routerIP}
                onChange={(event) => setRouterIP(event.target.value)}
                autoComplete="off"
              />
            </Field>
            <Field
              label="Device name"
              hint="Keep the existing name to preserve the Jio device identity."
            >
              <input
                value={hostname}
                onChange={(event) => setHostname(event.target.value)}
                autoComplete="off"
              />
            </Field>
            <div className="subtle-panel row-8">
              <ShieldCheck size={16} className="text-secondary" />
              <span className="small text-secondary">
                The refreshed credentials are encrypted before they are stored.
              </span>
            </div>
          </div>
        ) : null}

        {reauthStage === 'otp' ? (
          <div className="stack-16">
            <div className="auth-summary">
              <div>
                <strong>{routerIP}</strong>
                <span>{hostname}</span>
              </div>
              <button type="button" className="link-btn" onClick={() => setReauthStage('form')}>
                Edit
              </button>
            </div>
            <div className="otp-field">
              <span className="field-label">Verification code</span>
              <OtpInput
                length={5}
                value={otp}
                onChange={(value) => {
                  setOtp(value)
                  setOtpError('')
                }}
                onComplete={(value) => {
                  if (value !== lastSubmitted.current) {
                    lastSubmitted.current = value
                    verifyOTP(value)
                  }
                }}
                disabled={reauthBusy}
                invalid={Boolean(otpError)}
                autoFocus
              />
              {otpError ? (
                <span className="field-error" role="alert">
                  <CircleAlert size={13} /> {otpError}
                </span>
              ) : (
                <span className="field-hint">The code expires after 10 minutes.</span>
              )}
            </div>
            <div className="resend-row">
              <span>{resendIn > 0 ? `Resend in ${resendIn}s` : 'Didn’t get the code?'}</span>
              <button
                type="button"
                className="link-btn"
                onClick={requestOTP}
                disabled={reauthBusy || resendIn > 0}
              >
                Resend code
              </button>
            </div>
          </div>
        ) : null}

        {reauthStage === 'done' ? (
          <div className="success-state" style={{ padding: '8px 0' }}>
            <div className="success-icon">
              <Check size={24} />
            </div>
            <h3 style={{ fontSize: 16 }}>Credentials refreshed</h3>
            <p className="text-secondary small" style={{ marginTop: 6 }}>
              The engine is restarting with the new Jio configuration. Registration will return in a
              moment.
            </p>
          </div>
        ) : null}
      </Modal>

      <ConfirmDialog
        open={resetOpen}
        onClose={() => setResetOpen(false)}
        onConfirm={reset}
        title="Reset the Jio bridge?"
        description="This removes the Jio credentials from the encrypted store and stops the SIP engine. You will need to run the OTP setup again."
        confirmLabel="Reset bridge"
        requireText="RESET"
        busy={resetBusy}
      />
    </div>
  )
}
