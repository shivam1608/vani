import { useCallback, useEffect, useMemo, useState } from 'react'
import {
  ChevronDown,
  Laptop,
  Network as NetworkIcon,
  RefreshCw,
  Router,
  Smartphone,
  Wifi,
} from 'lucide-react'
import { Link } from 'react-router-dom'
import { api, NetworkInfo } from '../api'
import {
  Button,
  CopyButton,
  EmptyState,
  Notice,
  PageHeader,
  Pill,
} from '../components/ui'

function kindFor(name: string, loopback: boolean, family: string) {
  if (loopback) return { label: 'Loopback', tone: 'neutral' as const }
  if (name.startsWith('tailscale')) return { label: 'Tailnet', tone: 'info' as const }
  if (name.startsWith('docker') || name.startsWith('br-')) {
    return { label: 'Docker', tone: 'neutral' as const }
  }
  if (name.toLowerCase().includes('cloudflare') || name.startsWith('wg')) {
    return { label: 'Tunnel', tone: 'info' as const }
  }
  if (name.startsWith('wlan') || name.startsWith('wlp') || name.startsWith('wifi')) {
    return { label: family === 'ipv6' ? 'Wi-Fi · IPv6' : 'Wi-Fi', tone: 'success' as const }
  }
  return { label: family === 'ipv6' ? 'LAN · IPv6' : 'LAN', tone: 'success' as const }
}

export default function Network() {
  const [info, setInfo] = useState<NetworkInfo | null>(null)
  const [error, setError] = useState('')
  const [showIPv6, setShowIPv6] = useState(false)
  const [addressesOpen, setAddressesOpen] = useState(false)

  const load = useCallback(async () => {
    try {
      setInfo(await api<NetworkInfo>('/api/network'))
      setError('')
    } catch (err: any) {
      setError(err.message || 'Could not load network information')
    }
  }, [])

  useEffect(() => {
    load()
    const timer = window.setInterval(load, 10000)
    return () => window.clearInterval(timer)
  }, [load])

  const addresses = useMemo(() => {
    if (!info) return []
    return info.addresses.filter((address) => {
      if (!address.is_up || address.loopback) return false
      if (showIPv6) return true
      return address.family === 'ipv4'
    })
  }, [info, showIPv6])

  if (!info) {
    return (
      <div className="page">
        <PageHeader title="Network" description="Host interfaces and addresses." />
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
        title="Network"
        description="Host interfaces and addresses."
        actions={
          <Button variant="secondary" onClick={load}>
            <RefreshCw size={15} />
            Refresh
          </Button>
        }
      />

      {error ? <Notice tone="danger">{error}</Notice> : null}

      <div className="stack-16">
        <section className="card softphone-summary">
          <div className="row-8 between wrap">
            <div className="row-8">
              <Smartphone size={16} className="muted" />
              <strong>Softphone access</strong>
              <span className="text-secondary small">
                Listener and SIP credentials are managed on the Softphone page.
              </span>
            </div>
            <Link className="btn btn--secondary btn--sm" to="/softphone">
              Open Softphone
            </Link>
          </div>
        </section>

        <section className="card">
          <div className="card-head">
            <div>
              <h2>Network addresses</h2>
              <p>Use one of these addresses in your SIP client or integration.</p>
            </div>
            <button
              type="button"
              className="disclosure-btn"
              aria-expanded={addressesOpen}
              aria-controls="network-address-list"
              aria-label={addressesOpen ? 'Hide network addresses' : 'Show network addresses'}
              onClick={() => setAddressesOpen((value) => !value)}
            >
              {addressesOpen ? 'Hide' : 'Show'}
              <ChevronDown
                size={15}
                aria-hidden="true"
                className={`disclosure-chevron${addressesOpen ? ' is-open' : ''}`}
              />
            </button>
          </div>
          {addressesOpen ? (
            <div id="network-address-list">
              <div className="address-toolbar">
                <span className="muted small">{addresses.length} addresses</span>
                <label className="checkbox" style={{ fontSize: 12 }}>
                  <input
                    type="checkbox"
                    checked={showIPv6}
                    onChange={(event) => setShowIPv6(event.target.checked)}
                  />
                  Show IPv6
                </label>
              </div>
              {addresses.length === 0 ? (
                <EmptyState
                  icon={<NetworkIcon size={19} />}
                  title="No external interfaces"
                  description="This host only exposes loopback interfaces, or no interfaces are up."
                />
              ) : (
                <>
                  <div className="table-wrap table--addresses">
                    <table className="table address-table">
                      <thead>
                        <tr>
                          <th>Interface</th>
                          <th>Address</th>
                          <th>Network</th>
                          <th />
                        </tr>
                      </thead>
                      <tbody>
                        {addresses.map((address) => {
                          const kind = kindFor(address.name, address.loopback, address.family)
                          const endpoint = `${address.address}:${info.port}`
                          return (
                            <tr key={`${address.name}-${address.family}-${address.address}`}>
                              <td>
                                <span className="interface-name">
                                  {address.name.startsWith('tailscale') ? (
                                    <Wifi size={14} className="interface-icon" />
                                  ) : address.name.startsWith('docker') ? (
                                    <Laptop size={14} className="interface-icon" />
                                  ) : (
                                    <Router size={14} className="interface-icon" />
                                  )}
                                  {address.name}
                                </span>
                              </td>
                              <td className="mono">{endpoint}</td>
                              <td>
                                <Pill tone={kind.tone}>{kind.label}</Pill>
                              </td>
                              <td className="right">
                                <CopyButton value={endpoint} label="Copy" />
                              </td>
                            </tr>
                          )
                        })}
                      </tbody>
                    </table>
                  </div>
                  <div className="address-mobile-list">
                    {addresses.map((address) => {
                      const kind = kindFor(address.name, address.loopback, address.family)
                      const endpoint = `${address.address}:${info.port}`
                      return (
                        <div
                          className="key-mobile-item"
                          key={`${address.name}-${address.family}-${address.address}`}
                        >
                          <div className="row-8 between">
                            <span className="interface-name">
                              {address.name.startsWith('tailscale') ? (
                                <Wifi size={14} className="interface-icon" />
                              ) : address.name.startsWith('docker') ? (
                                <Laptop size={14} className="interface-icon" />
                              ) : (
                                <Router size={14} className="interface-icon" />
                              )}
                              {address.name}
                            </span>
                            <Pill tone={kind.tone}>{kind.label}</Pill>
                          </div>
                          <div className="row-8 between">
                            <code className="mono small">{endpoint}</code>
                            <CopyButton value={endpoint} label="Copy" />
                          </div>
                        </div>
                      )
                    })}
                  </div>
                </>
              )}
            </div>
          ) : null}
        </section>
      </div>
    </div>
  )
}
