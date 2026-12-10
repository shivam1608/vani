import { useCallback, useEffect, useState } from 'react'
import { Navigate, Route, Routes } from 'react-router-dom'
import { api, post, Session } from './api'
import Logo from './components/Logo'
import { Spinner } from './components/ui'
import Layout from './components/Layout'
import Login from './pages/Login'
import Setup from './pages/Setup'
import Overview from './pages/Overview'
import Calls from './pages/Calls'
import Network from './pages/Network'
import Softphone from './pages/Softphone'
import Mcp from './pages/Mcp'
import ApiKeys from './pages/ApiKeys'
import SettingsPage from './pages/Settings'
import Logs from './pages/Logs'
import Routing from './pages/Routing'

export default function App() {
  const [session, setSession] = useState<Session | null>(null)
  const [error, setError] = useState('')

  const refresh = useCallback(async () => {
    try {
      setSession(await api<Session>('/api/session'))
      setError('')
    } catch (err: any) {
      setError(err.message || 'Could not reach the Vani backend')
    }
  }, [])

  useEffect(() => {
    refresh()
  }, [refresh])

  if (error && !session) {
    return (
      <div className="splash">
        <div className="splash-inner">
          <Logo />
          <p className="text-secondary">The Vani backend is not responding.</p>
          <button type="button" className="btn btn--primary" onClick={refresh}>
            Retry
          </button>
        </div>
      </div>
    )
  }

  if (!session) {
    return (
      <div className="splash">
        <div className="splash-inner">
          <Logo />
          <div className="row-8 text-secondary">
            <Spinner /> Loading Vani…
          </div>
        </div>
      </div>
    )
  }

  if (!session.authenticated) {
    return session.initialized ? <Login onDone={refresh} /> : <Setup onDone={refresh} />
  }

  if (!session.setup_complete) {
    return <Setup onDone={refresh} />
  }

  const logout = async () => {
    await post('/api/logout')
    await refresh()
  }

  return (
    <Routes>
      <Route element={<Layout username={session.username || 'admin'} onLogout={logout} />}>
        <Route index element={<Overview />} />
        <Route path="calls" element={<Calls />} />
        <Route path="inbound" element={<Routing direction="inbound" />} />
        <Route path="outbound" element={<Routing direction="outbound" />} />
        <Route path="network" element={<Network />} />
        <Route path="softphone" element={<Softphone />} />
        <Route path="mcp" element={<Mcp />} />
        <Route path="keys" element={<ApiKeys />} />
        <Route path="settings" element={<SettingsPage />} />
        <Route path="logs" element={<Logs />} />
        <Route path="*" element={<Navigate to="/" replace />} />
      </Route>
    </Routes>
  )
}
