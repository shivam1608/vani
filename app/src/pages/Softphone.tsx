import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react'
import {
  ExternalLink,
  Eye,
  EyeOff,
  Globe2,
  RefreshCw,
  RotateCcw,
  ShieldCheck,
  Smartphone,
} from 'lucide-react'
import { api, NetworkInfo, Overview, post } from '../api'
import { AndroidLogo, AppleLogo, LinuxLogo, WindowsLogo } from '../components/PlatformLogos'
import {
  Button,
  ConfirmDialog,
  CopyButton,
  Notice,
  PageHeader,
  Switch,
} from '../components/ui'

type SoftphonePlatform = {
  platform: string
  logo: ReactNode
  apps: Array<{ name: string; url: string }>
}

const softphonePlatforms: SoftphonePlatform[] = [
  {
    platform: 'Windows',
    logo: <WindowsLogo />,
    apps: [
      { name: 'MicroSIP', url: 'https://www.microsip.org/' },
      { name: 'Zoiper', url: 'https://www.zoiper.com/' },
      { name: 'Linphone', url: 'https://www.linphone.org/' },
    ],
  },
  {
    platform: 'macOS',
    logo: <AppleLogo />,
    apps: [
      { name: 'Blink', url: 'https://icanblink.com/' },
      { name: 'Zoiper', url: 'https://www.zoiper.com/' },
      { name: 'Linphone', url: 'https://www.linphone.org/' },
    ],
  },
  {
    platform: 'Linux',
    logo: <LinuxLogo />,
    apps: [
      { name: 'Linphone', url: 'https://www.linphone.org/' },
      { name: 'Zoiper', url: 'https://www.zoiper.com/' },
    ],
  },
  {
    platform: 'Android',
    logo: <AndroidLogo />,
    apps: [
      { name: 'Linphone', url: 'https://www.linphone.org/' },
      { name: 'Zoiper', url: 'https://www.zoiper.com/' },
      { name: 'Sipnetic', url: 'https://sipnetic.com/' },
    ],
  },
]

export default function Softphone() {
  const [info, setInfo] = useState<NetworkInfo | null>(null)
  const [overview, setOverview] = useState<Overview | null>(null)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [busy, setBusy] = useState('')
  const [showPassword, setShowPassword] = useState(false)
  const [rotateOpen, setRotateOpen] = useState(false)

  const load = useCallback(async () => {
    try {
      const [network, state] = await Promise.all([
        api<NetworkInfo>('/api/network'),
        api<Overview>('/api/overview'),
      ])
      setInfo(network)
      setOverview(state)
      setError('')
    } catch (err: any) {
      setError(err.message || 'Could not load softphone settings')
    }
  }, [])

  useEffect(() => {
    load()
    const timer = window.setInterval(load, 10000)
    return () => window.clearInterval(timer)
  }, [load])

  const serverAddress = useMemo(() => {
    if (!info) return ''
    const dashboardHost = typeof window !== 'undefined' ? window.location.hostname : ''
    const external = info.addresses.filter(
      (address) => address.is_up && !address.loopback && address.family === 'ipv4',
    )
    const primary =
      external.find((address) => address.address === dashboardHost) || external[0]
    return primary ? `${primary.address}:${info.port}` : `<address>:${info.port}`
  }, [info])

  const setupComplete = overview?.setup_complete ?? false

  const toggleExposure = async (enabled: boolean) => {
    if (!setupComplete) {
      setError('Configure the Jio bridge before enabling softphones.')
      return
    }
    setBusy('expose')
    setError('')
    setNotice('')
    try {
      await post('/api/sip/expose', { enabled })
      await load()
      setNotice(
        enabled
          ? 'Softphone access enabled. Register a SIP client with the credentials below.'
          : 'Softphone access disabled. The SIP listener is loopback-only.',
      )
    } catch (err: any) {
      setError(err.message || 'Could not update softphone access')
    } finally {
      setBusy('')
    }
  }

  const rotate = async () => {
    setBusy('rotate')
    setError('')
    setNotice('')
    try {
      await post('/api/sip/credentials/rotate')
      setRotateOpen(false)
      setNotice('Softphone credentials rotated. Update any registered softphones.')
      await load()
    } catch (err: any) {
      setError(err.message || 'Could not rotate softphone credentials')
    } finally {
      setBusy('')
    }
  }

  if (!info) {
    return (
      <div className="page">
        <PageHeader
          title="Softphone"
          description="Enable LAN and tailnet access for SIP clients."
        />
        <div className="card">
          <div className="card-body stack-12">
            <div className="skeleton" style={{ width: '40%', height: 16 }} />
            <div className="skeleton" style={{ width: '65%' }} />
            <div className="skeleton" style={{ width: '55%' }} />
          </div>
        </div>
      </div>
    )
  }

  return (
    <div className="page">
      <PageHeader
        title="Softphone"
        description="Enable LAN and tailnet access for SIP clients, then register a softphone."
        actions={
          <Button variant="secondary" onClick={load}>
            <RefreshCw size={15} />
            Refresh
          </Button>
        }
      />

      {error ? <Notice tone="danger">{error}</Notice> : null}
      {notice ? <Notice tone="success">{notice}</Notice> : null}

      <div className="stack-16">
        <section className="card listener-card">
          <div className="card-head">
            <div>
              <h2>Softphone access</h2>
              <p>Controlled UDP SIP listener on port {info.port}.</p>
            </div>
            <div className="row-8">
              {busy === 'expose' ? <span className="muted small">Applying…</span> : null}
              <span className="switch-label">Enable softphones over network</span>
              <Switch
                checked={info.expose}
                onChange={toggleExposure}
                disabled={!setupComplete || Boolean(busy)}
                label="Enable softphones over network"
              />
            </div>
          </div>
          {info.expose ? (
            <div className="card-body">
              <div className="listener-status">
                <Globe2 size={15} />
                Softphones can reach {serverAddress}
              </div>
              <p className="text-secondary small" style={{ marginTop: 6, maxWidth: 620 }}>
                A SIP client on your LAN or tailnet can register with the credentials below.
              </p>
              <div className="meta-list" style={{ marginTop: 16 }}>
                <div className="meta-row">
                  <span className="meta-label">Bind address</span>
                  <span className="meta-value mono">
                    {info.bind}:{info.port}
                  </span>
                </div>
                <div className="meta-row">
                  <span className="meta-label">Transport</span>
                  <span className="meta-value">{info.transport}</span>
                </div>
                <div className="meta-row">
                  <span className="meta-label">
                    <ShieldCheck size={13} /> Local auth realm
                  </span>
                  <span className="meta-value mono">{info.local_realm}</span>
                </div>
              </div>
            </div>
          ) : !setupComplete ? (
            <div className="card-body">
              <Notice tone="warning">
                Configure the Jio line first. Softphone access is disabled until the bridge is
                provisioned.
              </Notice>
            </div>
          ) : null}
        </section>

        {info.expose ? (
          <div className="grid-2">
            <section className="card">
              <div className="card-head">
                <div>
                  <h2>Softphone credentials</h2>
                  <p>Shared by the Vani media server and any registered softphone.</p>
                </div>
                <Button variant="secondary" size="sm" onClick={() => setRotateOpen(true)}>
                  <RotateCcw size={14} />
                  Rotate
                </Button>
              </div>
              <div className="card-body stack-12">
                <div>
                  <div className="field-label">Username</div>
                  <div className="credential-value">
                    <code>{info.local_user}</code>
                    <CopyButton value={info.local_user} label="Copy" />
                  </div>
                </div>
                <div>
                  <div className="field-label">Password</div>
                  <div className="credential-value">
                    <code>{showPassword ? info.local_password : '••••••••••••••••••••'}</code>
                    <button
                      type="button"
                      className="icon-btn"
                      aria-label={showPassword ? 'Hide password' : 'Show password'}
                      onClick={() => setShowPassword((value) => !value)}
                    >
                      {showPassword ? <EyeOff size={14} /> : <Eye size={14} />}
                    </button>
                    <CopyButton value={info.local_password} label="Copy" />
                  </div>
                </div>
                <div>
                  <div className="field-label">Realm</div>
                  <div className="credential-value">
                    <code>{info.local_realm}</code>
                    <CopyButton value={info.local_realm} label="Copy" />
                  </div>
                </div>
                <p className="text-secondary small">
                  Rotating the password disconnects registered softphones until they use the new
                  one. The internal media server is restarted automatically.
                </p>
              </div>
            </section>

            <section className="card">
              <div className="card-head">
                <div>
                  <h2>Softphone setup</h2>
                  <p>Point any SIP client at the listener.</p>
                </div>
                <Smartphone size={16} className="muted" />
              </div>
              <div className="card-body">
                <div className="meta-list">
                  <div className="meta-row">
                    <span className="meta-label">Server</span>
                    <span className="meta-value mono row-8">
                      {serverAddress}
                      <CopyButton value={serverAddress} label="Copy" />
                    </span>
                  </div>
                  <div className="meta-row">
                    <span className="meta-label">Transport</span>
                    <span className="meta-value">{info.transport}</span>
                  </div>
                  <div className="meta-row">
                    <span className="meta-label">Username</span>
                    <span className="meta-value mono">{info.local_user}</span>
                  </div>
                  <div className="meta-row">
                    <span className="meta-label">Password</span>
                    <span className="meta-value">Softphone password</span>
                  </div>
                  <div className="meta-row">
                    <span className="meta-label">Codecs</span>
                    <span className="meta-value">AMR-WB, AMR, PCMU, PCMA, G.722</span>
                  </div>
                  <div className="meta-row">
                    <span className="meta-label">DTMF</span>
                    <span className="meta-value">RFC 4733</span>
                  </div>
                </div>
                <p className="text-secondary small" style={{ marginTop: 10 }}>
                  The Vani media server registers from localhost. Your phone registers from its
                  own address; both are accepted after digest auth.
                </p>
              </div>
            </section>
          </div>
        ) : null}

        <section className="softphone-recommend" aria-labelledby="recommended-softphones">
          <div className="softphone-recommend-head">
            <h2 id="recommended-softphones">Recommended softphones</h2>
            <p>Third-party SIP clients for each platform. Vani does not bundle these.</p>
          </div>
          <div className="softphone-os-grid">
            {softphonePlatforms.map((platform) => (
              <div className="softphone-os" key={platform.platform}>
                <span className="softphone-os-logo">{platform.logo}</span>
                <span className="softphone-os-name">{platform.platform}</span>
                <span className="softphone-links">
                  {platform.apps.map((app) => (
                    <a
                      key={app.name}
                      className="softphone-link"
                      href={app.url}
                      target="_blank"
                      rel="noreferrer noopener"
                    >
                      {app.name}
                      <ExternalLink size={11} aria-hidden="true" />
                    </a>
                  ))}
                </span>
              </div>
            ))}
          </div>
        </section>
      </div>

      <ConfirmDialog
        open={rotateOpen}
        onClose={() => setRotateOpen(false)}
        onConfirm={rotate}
        title="Rotate softphone password?"
        description="Registered softphones will lose access until they are updated with the new password. The internal media server restarts automatically."
        confirmLabel="Rotate password"
        busy={busy === 'rotate'}
      />
    </div>
  )
}
