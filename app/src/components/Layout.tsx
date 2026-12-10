import { useEffect, useState } from 'react'
import { NavLink, Outlet, useLocation } from 'react-router-dom'
import {
  Bot,
  KeyRound,
  LayoutDashboard,
  LogOut,
  Menu,
  Network,
  PhoneCall,
  PhoneIncoming,
  PhoneOutgoing,
  ScrollText,
  Settings,
  Smartphone,
  X,
} from 'lucide-react'
import { api, Overview } from '../api'
import Logo from './Logo'
import ThemeToggle from './ThemeToggle'
import { IconButton, registrationMeta } from './ui'

const groups = [
  {
    label: 'Workspace',
    items: [
      { to: '/', label: 'Overview', icon: LayoutDashboard },
      { to: '/calls', label: 'Calls', icon: PhoneCall },
    ],
  },
  {
    label: 'Routing',
    items: [
      { to: '/inbound', label: 'Inbound', icon: PhoneIncoming },
      { to: '/outbound', label: 'Outbound', icon: PhoneOutgoing },
    ],
  },
  {
    label: 'Platform',
    items: [
      { to: '/network', label: 'Network', icon: Network },
      { to: '/softphone', label: 'Softphone', icon: Smartphone },
      { to: '/mcp', label: 'MCP', icon: Bot },
      { to: '/keys', label: 'API keys', icon: KeyRound },
      { to: '/logs', label: 'Logs', icon: ScrollText },
    ],
  },
  {
    label: 'Configure',
    items: [{ to: '/settings', label: 'Settings', icon: Settings }],
  },
]

export default function Layout({ username, onLogout }: { username: string; onLogout: () => void }) {
  const [overview, setOverview] = useState<Overview | null>(null)
  const [open, setOpen] = useState(false)
  const location = useLocation()

  useEffect(() => {
    setOpen(false)
  }, [location.pathname])

  useEffect(() => {
    if (!open) return
    const previous = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    return () => {
      document.body.style.overflow = previous
    }
  }, [open])

  useEffect(() => {
    let alive = true
    const load = async () => {
      try {
        const data = await api<Overview>('/api/overview')
        if (alive) setOverview(data)
      } catch {
        /* status is best effort */
      }
    }
    load()
    const timer = window.setInterval(load, 6000)
    return () => {
      alive = false
      window.clearInterval(timer)
    }
  }, [])

  const meta = registrationMeta(overview?.daemon?.registration, overview?.daemon?.online ?? false)
  const online = Boolean(overview?.daemon?.online) && overview?.daemon?.registration === 'registered'
  const statusClass = online
    ? 'bridge-tag--online'
    : meta.tone === 'warning'
      ? 'bridge-tag--warning'
      : meta.tone === 'danger'
        ? 'bridge-tag--danger'
        : 'bridge-tag--neutral'
  const bridgeLabel = online ? 'Online' : meta.tone === 'warning' ? 'Starting' : 'Offline'

  return (
    <div className="app-shell">
      <a className="skip-link" href="#main-content">
        Skip to content
      </a>
      <header className="mobile-bar">
        <IconButton label="Open navigation" onClick={() => setOpen(true)}>
          <Menu size={20} />
        </IconButton>
        <NavLink to="/" className="logo-link" aria-label="Vani home">
          <Logo />
        </NavLink>
        <ThemeToggle compact />
      </header>

      {open ? (
        <button
          type="button"
          className="scrim"
          aria-label="Close navigation"
          onClick={() => setOpen(false)}
        />
      ) : null}

      <aside className={`sidebar${open ? ' is-open' : ''}`}>
        <div className="sidebar-top">
          <NavLink to="/" className="logo-link" aria-label="Vani home">
            <Logo />
          </NavLink>
          <IconButton label="Close navigation" className="sidebar-close" onClick={() => setOpen(false)}>
            <X size={18} />
          </IconButton>
        </div>

        <nav className="nav" aria-label="Primary">
          {groups.map((group) => (
            <div className="nav-group" key={group.label}>
              <span className="nav-label">{group.label}</span>
              {group.items.map((item) => {
                const Icon = item.icon
                return (
                  <NavLink
                    key={item.to}
                    to={item.to}
                    end={item.to === '/'}
                    className={({ isActive }) => `nav-item${isActive ? ' active' : ''}`}
                  >
                    <Icon size={17} aria-hidden="true" />
                    {item.label}
                  </NavLink>
                )
              })}
            </div>
          ))}
        </nav>

        <div className="sidebar-foot">
          <ThemeToggle className="theme-toggle--sidebar" />
          <div className="connection-card bridge-status">
            <span className="bridge-label">SIP bridge</span>
            <span className={`bridge-tag ${statusClass}`}>{bridgeLabel}</span>
          </div>

          <div className="account-row">
            <span className="avatar" aria-hidden="true">
              {username.slice(0, 1).toUpperCase()}
            </span>
            <span className="account-name">{username}</span>
            <IconButton label="Log out" onClick={onLogout}>
              <LogOut size={16} />
            </IconButton>
          </div>
        </div>
      </aside>

      <main className="main" id="main-content">
        <Outlet />
      </main>
    </div>
  )
}
