import { useCallback, useEffect, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import {
  ArrowRight,
  AudioLines,
  CheckCircle2,
  ChevronRight,
  CircleAlert,
  Clock3,
  Eye,
  EyeOff,
  Globe2,
  PhoneCall,
  PhoneIncoming,
  PhoneOutgoing,
  Play,
  RadioTower,
  RefreshCw,
  Router,
  Server,
  ShieldCheck,
  Square,
  Terminal,
} from 'lucide-react'
import {
  api,
  DashboardCall,
  displayNumber,
  duration,
  formatRelative,
  formatUptime,
  humanize,
  Overview as OverviewData,
  post,
} from '../api'
import {
  Button,
  callTone,
  CopyButton,
  CopyChip,
  EmptyState,
  PageHeader,
  Pill,
  registrationMeta,
} from '../components/ui'

function statusOk(registration?: string) {
  return registration === 'registered'
}

export default function Overview() {
  const [data, setData] = useState<OverviewData | null>(null)
  const [calls, setCalls] = useState<DashboardCall[]>([])
  const [error, setError] = useState('')
  const [busy, setBusy] = useState('')
  const [privacy, setPrivacy] = useState(() => {
    try {
      return window.localStorage.getItem('vani:privacy') === '1'
    } catch {
      return false
    }
  })
  const navigate = useNavigate()

  useEffect(() => {
    try {
      window.localStorage.setItem('vani:privacy', privacy ? '1' : '0')
    } catch {
      // Ignore storage failures; the toggle still works for this session.
    }
  }, [privacy])

  const load = useCallback(async () => {
    try {
      const [overview, list] = await Promise.all([
        api<OverviewData>('/api/overview'),
        api<{ calls: DashboardCall[] }>('/api/calls?limit=5'),
      ])
      setData(overview)
      setCalls(list.calls || [])
      setError('')
    } catch (err: any) {
      setError(err.message || 'Could not load the overview')
    }
  }, [])

  useEffect(() => {
    load()
    const timer = window.setInterval(load, 5000)
    return () => window.clearInterval(timer)
  }, [load])

  const action = async (name: 'up' | 'down' | 'restart') => {
    setBusy(name)
    setError('')
    try {
      await post(`/api/sip/${name}`)
      await load()
    } catch (err: any) {
      setError(
        err.message ||
          `Could not ${name === 'up' ? 'start' : name === 'down' ? 'stop' : 'restart'} SIP`,
      )
    } finally {
      setBusy('')
    }
  }

  if (!data) {
    return (
      <div className="page">
        <PageHeader title="Overview" description="Your line, bridge, and API in one place." />
        {error ? (
          <div className="notice notice--danger">
            <CircleAlert size={17} />
            <span>{error}</span>
            <button type="button" className="link-btn" onClick={load}>
              Retry
            </button>
          </div>
        ) : null}
        <div className="card">
          <div className="card-body stack-12">
            <div className="skeleton" style={{ width: '38%', height: 16 }} />
            <div className="skeleton" style={{ width: '62%' }} />
            <div className="skeleton" style={{ width: '48%' }} />
          </div>
        </div>
      </div>
    )
  }

  const daemon = data.daemon
  const meta = registrationMeta(daemon?.registration, daemon?.online ?? false)
  const engineRunning = Boolean(daemon?.engine?.startsWith('running'))
  const mediaRunning = Boolean(data.media?.running)
  const bridgeTone =
    meta.tone === 'success'
      ? 'online'
      : meta.tone === 'warning'
        ? 'warning'
        : meta.tone === 'danger'
          ? 'danger'
          : 'neutral'
  const exposed = data.expose
  const addresses = (data.addresses || []).filter(
    (address) => address.family === 'ipv4' && address.is_up && !address.loopback,
  )
  const jioConfigured = Boolean(data.jio?.configured)
  const apiOk = Boolean(data.account_sid)
  const blur = privacy ? 'privacy-blur' : ''

  const edgeSip = jioConfigured
  const edgeMedia = statusOk(daemon?.registration) || mediaRunning
  const edgeApi = mediaRunning && apiOk

  return (
    <div className="page">
      <PageHeader
        title="Overview"
        description="Your JioFiber line, SIP bridge, and Twilio-compatible API at a glance."
        actions={
          <>
            <Button variant="secondary" onClick={() => action('restart')} disabled={Boolean(busy)}>
              <RefreshCw size={15} />
              {busy === 'restart' ? 'Restarting…' : 'Restart SIP'}
            </Button>
            <Button
              variant="secondary"
              className="btn--icon"
              onClick={() => setPrivacy((value) => !value)}
              aria-label={privacy ? 'Show confidential details' : 'Hide confidential details'}
              title={privacy ? 'Show confidential details' : 'Hide confidential details'}
              aria-pressed={privacy}
            >
              {privacy ? <Eye size={16} /> : <EyeOff size={16} />}
            </Button>
            {data.desired_up ? (
              <Button variant="secondary" onClick={() => action('down')} disabled={Boolean(busy)}>
                <Square size={14} />
                {busy === 'down' ? 'Stopping…' : 'Stop'}
              </Button>
            ) : (
              <Button variant="primary" onClick={() => action('up')} disabled={Boolean(busy)}>
                <Play size={14} />
                {busy === 'up' ? 'Starting…' : 'Start SIP'}
              </Button>
            )}
          </>
        }
      />

      {error ? (
        <div className="notice notice--danger" role="alert">
          <CircleAlert size={17} />
          <span>{error}</span>
          <button type="button" className="link-btn" onClick={load}>
            Retry
          </button>
        </div>
      ) : null}

      {!daemon?.online ? (
        <div className="notice notice--warning">
          <CircleAlert size={17} />
          <div>
            <strong>jio-sipd is offline.</strong> Check that the <code>sipd</code> container is
            running and the shared control socket volume is mounted.
          </div>
        </div>
      ) : null}

      <section className="card line-card">
        <div className="line-top">
          <div>
            <span className="line-label">JioFiber line</span>
            <div className={`line-id ${blur}`}>
              {data.jio?.public_id || 'No Jio line configured'}
            </div>
            <div className="line-meta">
              <span>
                Realm <strong className={blur}>{data.jio?.realm || '—'}</strong>
              </span>
              <span>
                Router <strong className={blur}>{data.jio?.proxy_host || '—'}</strong>
              </span>
              <span>
                Device <strong>{data.jio?.hostname || '—'}</strong>
              </span>
            </div>
          </div>
          <div className="line-status">
            <span className={`bridge-tag bridge-tag--${bridgeTone}`}>{meta.label}</span>
            <span className="status-detail" title={daemon?.last || ''}>
              {daemon?.last || 'Waiting for the first engine event'}
            </span>
          </div>
        </div>

        <div className="health-grid">
          <div className="health-item">
            <span className="health-label">SIP registration</span>
            <span className="health-value">
              {meta.label}
              {meta.tone === 'success' ? (
                <CheckCircle2 size={14} className="text-success" />
              ) : meta.tone === 'danger' ? (
                <CircleAlert size={14} className="text-danger" />
              ) : (
                <Clock3 size={14} className="text-warning" />
              )}
            </span>
          </div>
          <div className="health-item">
            <span className="health-label">
              <Server size={13} /> Engine
            </span>
            <span className="health-value">
              {engineRunning ? 'Running' : 'Stopped'}
              {daemon?.engine_pid ? (
                <span className="mono small">pid {daemon.engine_pid}</span>
              ) : null}
            </span>
          </div>
          <div className="health-item">
            <span className="health-label">
              <AudioLines size={13} /> Media
            </span>
            <span className="health-value">
              {mediaRunning ? 'Ready' : 'Offline'}
              <span className="mono small">{data.media?.listen || ''}</span>
            </span>
          </div>
          <div className="health-item">
            <span className="health-label">
              <Clock3 size={13} /> Uptime
            </span>
            <span className="health-value">{formatUptime(data.uptime)}</span>
          </div>
        </div>

        <div className="path-row" aria-label="Bridge path">
          <span className={`path-node${jioConfigured ? ' is-ok' : ''}`}>
            <Router size={14} /> Jio ONT
          </span>
          <span className={`path-edge${edgeSip ? ' is-ok' : ''}`} />
          <span className={`path-node${statusOk(daemon?.registration) ? ' is-ok' : ''}`}>
            <RadioTower size={14} /> SIP
          </span>
          <span className={`path-edge${edgeMedia ? ' is-ok' : ''}`} />
          <span className={`path-node${mediaRunning ? ' is-ok' : ''}`}>
            <AudioLines size={14} /> Media
          </span>
          <span className={`path-edge${edgeApi ? ' is-ok' : ''}`} />
          <span className={`path-node${apiOk ? ' is-ok' : ''}`}>
            <Globe2 size={14} /> API
          </span>
        </div>
      </section>

      <div className="overview-grid">
        <section className="card recent-calls">
          <div className="card-head">
            <div>
              <h2>Recent calls</h2>
              <p>The latest activity on this line.</p>
            </div>
            <Link className="link-btn" to="/calls">
              View all <ArrowRight size={14} />
            </Link>
          </div>
          {calls.length === 0 ? (
            <EmptyState
              icon={<PhoneCall size={19} />}
              title="No calls yet"
              description="Place a test call or point your app at the Twilio-compatible API to get started."
              action={
                <Link className="btn btn--secondary btn--sm" to="/calls">
                  Make a call
                </Link>
              }
            />
          ) : (
            <div className="recent-list">
              {calls.map((call) => {
                const inbound = call.direction === 'inbound'
                const other = inbound ? call.from : call.to
                return (
                  <button
                    type="button"
                    className="recent-row"
                    key={call.sid}
                    onClick={() => navigate(`/calls?call=${call.sid}`)}
                  >
                    <span className={`direction-icon${inbound ? ' inbound' : ''}`}>
                      {inbound ? <PhoneIncoming size={14} /> : <PhoneOutgoing size={14} />}
                    </span>
                    <span className="recent-copy">
                      <strong className={blur}>{displayNumber(other)}</strong>
                      <span>
                        {inbound ? 'Inbound' : 'Outbound'}
                        {call.duration > 0 ? ` · ${duration(call.duration)}` : ''} ·{' '}
                        {formatRelative(call.created_at)}
                      </span>
                    </span>
                    <Pill tone={callTone(call.status)} dot>
                      {humanize(call.status)}
                    </Pill>
                    <ChevronRight size={15} className="muted" />
                  </button>
                )
              })}
            </div>
          )}
        </section>

        <section className="card exposure-card">
          <div className="card-head">
            <div>
              <h2>Network exposure</h2>
              <p>Where the SIP listener is reachable.</p>
            </div>
            <Pill tone={exposed ? 'success' : 'neutral'} dot>
              {exposed ? 'Exposed' : 'Private'}
            </Pill>
          </div>
          <div className="card-body">
            <div className="exposure-switch-row">
              <div>
                <div className="exposure-title">
                  {exposed ? 'LAN and tailnet access' : 'Loopback only'}
                </div>
                <p className="exposure-copy">
                  {exposed
                    ? 'Softphones can register with local digest auth.'
                    : 'Only the internal media pipeline can reach the SIP listener.'}
                </p>
              </div>
              <Link className="btn btn--secondary btn--sm" to="/network">
                Manage
              </Link>
            </div>

            <div className="address-list">
              {exposed && addresses.length > 0 ? (
                addresses
                  .slice(0, 3)
                  .map((address) => (
                    <CopyChip
                      key={`${address.name}-${address.address}`}
                      value={`${address.address}:${data.sip_port}`}
                      blurred={privacy}
                    />
                  ))
              ) : (
                <CopyChip value={`127.0.0.1:${data.sip_port}`} blurred={privacy} />
              )}
            </div>

            <hr className="divider" />
            <div className="meta-list">
              <div className="meta-row">
                <span className="meta-label">
                  <ShieldCheck size={13} /> Local auth
                </span>
                <span className="meta-value text-success">Enabled</span>
              </div>
              <div className="meta-row">
                <span className="meta-label">
                  <Router size={13} /> Bind
                </span>
                <span className="meta-value mono">
                  {exposed ? `0.0.0.0:${data.sip_port}` : `127.0.0.1:${data.sip_port}`}
                </span>
              </div>
            </div>
          </div>
        </section>
      </div>

      <section className="card api-strip">
        <div className="api-copy">
          <span className="api-icon">
            <Terminal size={17} />
          </span>
          <div>
            <h2>Twilio-compatible API</h2>
            <p>Use your existing Twilio tooling against this line.</p>
            <div className="api-endpoint">
              <code>
                POST /v1/Accounts/
                <span className={blur}>{data.account_sid}</span>
                /Calls.json
              </code>
              <CopyButton value={`POST /v1/Accounts/${data.account_sid}/Calls.json`} label="Copy" />
            </div>
          </div>
        </div>
        <div className="row-8">
          <Link className="btn btn--secondary btn--sm" to="/keys">
            API keys
          </Link>
          <Link className="btn btn--primary btn--sm" to="/calls">
            Make a call
            <ArrowRight size={14} />
          </Link>
        </div>
      </section>
    </div>
  )
}
