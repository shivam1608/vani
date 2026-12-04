import { useState } from 'react'
import { AudioLines, Eye, EyeOff, RadioTower, ShieldCheck } from 'lucide-react'
import { post } from '../api'
import Logo from '../components/Logo'
import ThemeToggle from '../components/ThemeToggle'
import { Button, Field, Notice } from '../components/ui'

export default function Login({ onDone }: { onDone: () => void }) {
  const [username, setUsername] = useState('admin')
  const [password, setPassword] = useState('')
  const [visible, setVisible] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  const submit = async (event: React.FormEvent) => {
    event.preventDefault()
    setBusy(true)
    setError('')
    try {
      await post('/api/login', { username, password })
      onDone()
    } catch (err: any) {
      setError(err.message || 'Sign in failed')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="auth-page">
      <div className="auth-frame">
        <aside className="auth-aside">
          <div className="auth-grid" aria-hidden="true" />
          <div className="auth-aside-content">
            <Logo variant="light" />
            <h2>Your line, in your hands.</h2>
            <p>
              Sign in to manage the JioFiber bridge, your Twilio-compatible API, and call media
              from one place.
            </p>
            <ul className="auth-points">
              <li>
                <ShieldCheck size={15} />
                Jio credentials stay encrypted on this machine.
              </li>
              <li>
                <RadioTower size={15} />
                SIP stays private until you expose it.
              </li>
              <li>
                <AudioLines size={15} />
                Take over call audio over a WebSocket.
              </li>
            </ul>
            <div className="auth-aside-foot">Self-hosted · no cloud dependency for the bridge</div>
          </div>
        </aside>

        <main className="auth-main">
          <ThemeToggle compact className="theme-toggle--auth-main" />
          <div className="auth-inner">
            <div className="auth-title">
              <h1>Sign in</h1>
              <p>Use the admin account for this Vani instance.</p>
            </div>

            <form className="auth-form" onSubmit={submit}>
              {error ? <Notice tone="danger">{error}</Notice> : null}

              <Field label="Username">
                <input
                  value={username}
                  onChange={(event) => setUsername(event.target.value)}
                  autoComplete="username"
                  autoFocus
                />
              </Field>

              <Field label="Password">
                <div className="password-wrap">
                  <input
                    type={visible ? 'text' : 'password'}
                    value={password}
                    onChange={(event) => setPassword(event.target.value)}
                    autoComplete="current-password"
                  />
                  <button
                    type="button"
                    className="icon-btn password-toggle"
                    aria-label={visible ? 'Hide password' : 'Show password'}
                    onClick={() => setVisible((value) => !value)}
                  >
                    {visible ? <EyeOff size={16} /> : <Eye size={16} />}
                  </button>
                </div>
              </Field>

              <Button type="submit" variant="primary" className="btn--wide" loading={busy}>
                {busy ? 'Signing in…' : 'Sign in'}
              </Button>
            </form>

            <div className="auth-footnote">
              This dashboard is self-hosted. There is no password recovery email. If you lose
              access, use the host machine to reset the admin account.
            </div>
          </div>
        </main>
      </div>
    </div>
  )
}
