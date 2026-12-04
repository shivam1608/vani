import { useEffect, useRef, useState } from 'react'
import {
  ArrowRight,
  Check,
  Eye,
  EyeOff,
  KeyRound,
  RadioTower,
  ShieldCheck,
  Smartphone,
} from 'lucide-react'
import { Account, api, post, Session, Settings, SetupState } from '../api'
import Logo from '../components/Logo'
import ThemeToggle from '../components/ThemeToggle'
import OtpInput from '../components/OtpInput'
import { Button, CopyButton, Field, Notice, Spinner } from '../components/ui'

type Stage = 'loading' | 'admin' | 'connect' | 'otp' | 'done'

const steps = ['Account', 'Connect', 'Ready']

export default function Setup({ onDone }: { onDone: () => void }) {
  const [stage, setStage] = useState<Stage>('loading')
  const [setupState, setSetupState] = useState<SetupState | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  const [username, setUsername] = useState('admin')
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const [showPassword, setShowPassword] = useState(false)
  const [setupToken, setSetupToken] = useState('')

  const [routerIP, setRouterIP] = useState('192.168.29.1')
  const [hostname, setHostname] = useState('JioVani')
  const [nwkIntf, setNwkIntf] = useState('wifi')
  const [advancedOpen, setAdvancedOpen] = useState(false)
  const [otpSession, setOtpSession] = useState('')
  const [otp, setOtp] = useState('')
  const [otpError, setOtpError] = useState('')
  const [resendIn, setResendIn] = useState(0)
  const lastSubmitted = useRef('')

  const [account, setAccount] = useState<Account | null>(null)
  const [line, setLine] = useState('')
  const [showToken, setShowToken] = useState(false)

  useEffect(() => {
    let alive = true
    const load = async () => {
      try {
        const [state, session] = await Promise.all([
          api<SetupState>('/api/setup/state'),
          api<Session>('/api/session'),
        ])
        if (!alive) return
        setSetupState(state)
        if (state.jio_configured && state.setup_complete) {
          setStage('done')
        } else if (!session.authenticated && !state.initialized) {
          setStage('admin')
        } else if (!session.authenticated) {
          onDone()
        } else {
          setStage('connect')
        }
      } catch (err: any) {
        if (alive) setError(err.message || 'Could not load setup state')
      }
    }
    load()
    return () => {
      alive = false
    }
  }, [onDone])

  useEffect(() => {
    if (resendIn <= 0) return
    const timer = window.setTimeout(() => setResendIn((value) => value - 1), 1000)
    return () => window.clearTimeout(timer)
  }, [resendIn])

  useEffect(() => {
    if (stage !== 'done') return
    let alive = true
    const load = async () => {
      try {
        const [acct, settings] = await Promise.all([
          api<Account>('/api/account'),
          api<Settings>('/api/settings'),
        ])
        if (!alive) return
        setAccount(acct)
        setLine(settings.public_id || '')
      } catch (err: any) {
        if (alive) setError(err.message || 'Could not load account details')
      }
    }
    load()
    return () => {
      alive = false
    }
  }, [stage])

  const submitAdmin = async (event: React.FormEvent) => {
    event.preventDefault()
    if (password.length < 8) {
      setError('Use at least 8 characters for the admin password.')
      return
    }
    if (password !== confirm) {
      setError('The two passwords do not match.')
      return
    }
    setBusy(true)
    setError('')
    try {
      await post('/api/setup/admin', { username, password }, setupToken || undefined)
      setStage('connect')
    } catch (err: any) {
      setError(err.message || 'Could not create the admin account')
    } finally {
      setBusy(false)
    }
  }

  const requestOTP = async () => {
    setBusy(true)
    setError('')
    setOtpError('')
    try {
      const res = await post<{ session_id: string }>('/api/setup/otp/request', {
        router_ip: routerIP,
        hostname,
        nwk_intf: nwkIntf,
      })
      setOtpSession(res.session_id)
      setOtp('')
      lastSubmitted.current = ''
      setResendIn(30)
      setStage('otp')
    } catch (err: any) {
      setError(err.message || 'Could not request a code from the Jio router')
    } finally {
      setBusy(false)
    }
  }

  const verifyOTP = async (code: string) => {
    if (code.length !== 5 || busy) return
    setBusy(true)
    setOtpError('')
    setError('')
    try {
      await post('/api/setup/otp/verify', { session_id: otpSession, otp: code })
      setStage('done')
    } catch (err: any) {
      setOtpError(err.message || 'The code could not be verified')
    } finally {
      setBusy(false)
    }
  }

  const currentStep = stage === 'admin' ? 0 : stage === 'connect' || stage === 'otp' ? 1 : 2

  return (
    <div className="auth-page">
      <div className="auth-frame auth-frame--single">
        <main className="auth-main">
          <div className="auth-inner">
            <div className="auth-brand">
              <Logo />
              <ThemeToggle compact className="auth-brand-toggle" />
            </div>

            <div className="stepper" aria-label="Setup progress">
              {steps.map((label, index) => (
                <div key={label} style={{ display: 'contents' }}>
                  <div
                    className={`step${index < currentStep ? ' is-done' : ''}${
                      index === currentStep ? ' is-active' : ''
                    }`}
                    aria-current={index === currentStep ? 'step' : undefined}
                  >
                    <span className="step-num">
                      {index < currentStep ? <Check size={12} /> : index + 1}
                    </span>
                    {label}
                  </div>
                  {index < steps.length - 1 ? <span className="step-line" /> : null}
                </div>
              ))}
            </div>

            {error ? <Notice tone="danger">{error}</Notice> : null}

            {stage === 'loading' ? (
              <div className="center-block">
                <Spinner size={20} />
                <p className="text-secondary">Checking this instance…</p>
              </div>
            ) : null}

            {stage === 'admin' ? (
              <>
                <div className="auth-title">
                  <h1>Create your admin account</h1>
                  <p>
                    This account controls the bridge. Use a long password and keep it on this
                    machine.
                  </p>
                </div>
                <form className="auth-form" onSubmit={submitAdmin}>
                  <Field label="Username">
                    <input
                      value={username}
                      onChange={(event) => setUsername(event.target.value)}
                      autoComplete="username"
                      autoFocus
                    />
                  </Field>
                  <Field label="Password" hint="At least 8 characters.">
                    <div className="password-wrap">
                      <input
                        type={showPassword ? 'text' : 'password'}
                        value={password}
                        onChange={(event) => setPassword(event.target.value)}
                        autoComplete="new-password"
                      />
                      <button
                        type="button"
                        className="icon-btn password-toggle"
                        aria-label={showPassword ? 'Hide password' : 'Show password'}
                        onClick={() => setShowPassword((value) => !value)}
                      >
                        {showPassword ? <EyeOff size={16} /> : <Eye size={16} />}
                      </button>
                    </div>
                  </Field>
                  <Field label="Confirm password">
                    <input
                      type="password"
                      value={confirm}
                      onChange={(event) => setConfirm(event.target.value)}
                      autoComplete="new-password"
                    />
                  </Field>
                  <details
                    className="advanced"
                    open={advancedOpen}
                    onToggle={(event) => setAdvancedOpen((event.target as HTMLDetailsElement).open)}
                  >
                    <summary>Optional setup token</summary>
                    <Field
                      label="Setup token"
                      hint="Only needed when VANI_SETUP_TOKEN is configured on the host."
                    >
                      <input
                        value={setupToken}
                        onChange={(event) => setSetupToken(event.target.value)}
                        autoComplete="off"
                      />
                    </Field>
                  </details>
                  <Button type="submit" variant="primary" className="btn--wide" loading={busy}>
                    {busy ? 'Creating account…' : 'Create account'}
                    {!busy ? <ArrowRight size={16} /> : null}
                  </Button>
                </form>
              </>
            ) : null}

            {stage === 'connect' ? (
              <>
                <div className="auth-title">
                  <h1>Connect your JioFiber</h1>
                  <p>
                    Vani asks the router to send a one-time code to the mobile number registered
                    with your JioFiber connection.
                  </p>
                </div>
                <form
                  className="auth-form"
                  onSubmit={(event) => {
                    event.preventDefault()
                    requestOTP()
                  }}
                >
                  <Field label="Jio router address" hint="Usually 192.168.29.1.">
                    <input
                      value={routerIP}
                      onChange={(event) => setRouterIP(event.target.value)}
                      inputMode="url"
                      autoComplete="off"
                      autoFocus
                    />
                  </Field>
                  <Field label="Device name" hint="Keep this name stable after provisioning.">
                    <input
                      value={hostname}
                      onChange={(event) => setHostname(event.target.value)}
                      autoComplete="off"
                    />
                  </Field>
                  <details
                    className="advanced"
                    open={advancedOpen}
                    onToggle={(event) => setAdvancedOpen((event.target as HTMLDetailsElement).open)}
                  >
                    <summary>Network interface</summary>
                    <Field
                      label="Interface reported to Jio"
                      hint="Use wifi unless the router requires a different interface label."
                    >
                      <input
                        value={nwkIntf}
                        onChange={(event) => setNwkIntf(event.target.value)}
                        autoComplete="off"
                      />
                    </Field>
                  </details>
                  <div className="subtle-panel row-8">
                    <ShieldCheck size={16} className="text-secondary" />
                    <span className="small text-secondary">
                      The Jio password is stored encrypted and never written to the SIP daemon.
                    </span>
                  </div>
                  <Button type="submit" variant="primary" className="btn--wide" loading={busy}>
                    {busy ? 'Requesting code…' : 'Send code'}
                    {!busy ? <ArrowRight size={16} /> : null}
                  </Button>
                </form>
              </>
            ) : null}

            {stage === 'otp' ? (
              <>
                <div className="auth-title">
                  <h1>Enter the verification code</h1>
                  <p>
                    We sent a 5-digit code to the mobile number linked to this JioFiber connection.
                  </p>
                </div>
                <div className="auth-form">
                  <div className="auth-summary">
                    <div>
                      <strong>{routerIP}</strong>
                      <span>{hostname}</span>
                    </div>
                    <button type="button" className="link-btn" onClick={() => setStage('connect')}>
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
                      disabled={busy}
                      invalid={Boolean(otpError)}
                      autoFocus
                    />
                    {otpError ? (
                      <span className="field-error" role="alert">
                        {otpError}
                      </span>
                    ) : (
                      <span className="field-hint">The code expires after 10 minutes.</span>
                    )}
                  </div>

                  <Button
                    type="button"
                    variant="primary"
                    className="btn--wide"
                    onClick={() => verifyOTP(otp)}
                    disabled={otp.length !== 5}
                    loading={busy}
                  >
                    {busy ? 'Verifying…' : 'Verify and finish'}
                  </Button>

                  <div className="resend-row">
                    <span>
                      {resendIn > 0
                        ? `Didn’t get it? Resend in ${resendIn}s`
                        : 'Didn’t get the code?'}
                    </span>
                    <button
                      type="button"
                      className="link-btn"
                      onClick={requestOTP}
                      disabled={busy || resendIn > 0}
                    >
                      Resend code
                    </button>
                  </div>
                </div>
              </>
            ) : null}

            {stage === 'done' ? (
              <div className="success-state">
                <div className="success-icon">
                  <Check size={26} />
                </div>
                <h1>Your bridge is ready.</h1>
                <p>
                  The Jio line is provisioned and the SIP daemon has been configured. The dashboard
                  will show registration as it comes online.
                </p>

                <div className="credential-block">
                  <div className="credential-row">
                    <span>Jio line</span>
                    <code>{line || 'Provisioned'}</code>
                  </div>
                  <div className="credential-row">
                    <span>SIP listener</span>
                    <code>
                      {setupState?.expose ? 'Exposed to the network' : 'Private · loopback only'}
                    </code>
                  </div>
                  <div className="credential-row">
                    <span>Account SID</span>
                    <code>{account?.sid || 'Loading…'}</code>
                    {account ? <CopyButton value={account.sid} label="Copy" /> : null}
                  </div>
                  <div className="credential-row">
                    <span>Auth token</span>
                    <code>
                      {account ? (showToken ? account.auth_token : '••••••••••••••••') : 'Loading…'}
                    </code>
                    {account ? (
                      <>
                        <button
                          type="button"
                          className="icon-btn"
                          aria-label={showToken ? 'Hide auth token' : 'Show auth token'}
                          onClick={() => setShowToken((value) => !value)}
                        >
                          {showToken ? <EyeOff size={14} /> : <Eye size={14} />}
                        </button>
                        <CopyButton value={account.auth_token} label="Copy" />
                      </>
                    ) : null}
                  </div>
                </div>

                <div className="next-steps">
                  <div className="next-step">
                    <RadioTower size={15} />
                    Expose SIP to your LAN or tailnet when you want a softphone.
                  </div>
                  <div className="next-step">
                    <Smartphone size={15} />
                    Place a test call from the Calls page to check the line.
                  </div>
                  <div className="next-step">
                    <KeyRound size={15} />
                    Create an API key for each integration that calls Vani.
                  </div>
                </div>

                <Button
                  type="button"
                  variant="primary"
                  className="btn--wide"
                  onClick={onDone}
                  style={{ marginTop: 20 }}
                >
                  Open dashboard
                  <ArrowRight size={16} />
                </Button>
              </div>
            ) : null}
          </div>
        </main>
      </div>
    </div>
  )
}
