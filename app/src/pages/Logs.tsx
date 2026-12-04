import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { RefreshCw, ScrollText, Search } from 'lucide-react'
import { api, LogEntry } from '../api'
import { Button, CopyButton, EmptyState, Notice, PageHeader, Spinner } from '../components/ui'

type LogsResponse = {
  sipd: string
  backend: LogEntry[]
  error?: string
}

export default function Logs() {
  const [engineLogs, setEngineLogs] = useState('')
  const [backendLogs, setBackendLogs] = useState<LogEntry[]>([])
  const [error, setError] = useState('')
  const [tab, setTab] = useState<'engine' | 'backend'>('backend')
  const [follow, setFollow] = useState(true)
  const [query, setQuery] = useState('')
  const [loading, setLoading] = useState(true)
  const preRef = useRef<HTMLPreElement>(null)
  const listRef = useRef<HTMLDivElement>(null)

  const load = useCallback(async () => {
    try {
      const data = await api<LogsResponse>('/api/sip/logs?lines=500')
      setEngineLogs(data.sipd || '')
      setBackendLogs(data.backend || [])
      setError(data.error || '')
    } catch (err: any) {
      setError(err.message || 'Could not load logs')
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    load()
    const timer = window.setInterval(load, 3000)
    return () => window.clearInterval(timer)
  }, [load])

  useEffect(() => {
    if (typeof EventSource === 'undefined') return
    const source = new EventSource('/api/logs/stream')
    source.addEventListener('log', (event) => {
      try {
        const entry = JSON.parse((event as MessageEvent).data) as LogEntry
        setBackendLogs((prev) => [...prev.slice(-900), entry])
      } catch {
        /* ignore malformed events */
      }
    })
    source.onerror = () => source.close()
    return () => source.close()
  }, [])

  const engineLines = useMemo(() => {
    const lines = engineLogs.split('\n')
    if (!query.trim()) return lines
    const needle = query.toLowerCase()
    return lines.filter((line) => line.toLowerCase().includes(needle))
  }, [engineLogs, query])

  const filteredBackend = useMemo(() => {
    const needle = query.trim().toLowerCase()
    if (!needle) return backendLogs
    return backendLogs.filter((entry) =>
      `${entry.source} ${entry.level} ${entry.message}`.toLowerCase().includes(needle),
    )
  }, [backendLogs, query])

  useEffect(() => {
    if (!follow) return
    if (tab === 'engine' && preRef.current) {
      preRef.current.scrollTop = preRef.current.scrollHeight
    }
    if (tab === 'backend' && listRef.current) {
      listRef.current.scrollTop = listRef.current.scrollHeight
    }
  }, [engineLines, filteredBackend, follow, tab])

  const currentText =
    tab === 'engine'
      ? engineLines.join('\n')
      : filteredBackend
          .map(
            (entry) =>
              `${new Date(entry.time).toLocaleTimeString()} ${entry.source} ${entry.message}`,
          )
          .join('\n')

  return (
    <div className="page">
      <PageHeader
        title="Logs"
        description="Control-plane logs from Vani and engine output from jio-sipd."
        actions={
          <>
            <Button variant="secondary" onClick={load}>
              <RefreshCw size={15} />
              Refresh
            </Button>
            <CopyButton value={currentText} label="Copy" />
          </>
        }
      />

      {error ? (
        <Notice tone="warning">Engine logs are temporarily unavailable: {error}</Notice>
      ) : null}

      <section className="card">
        <div className="log-toolbar">
          <div className="tabs" role="tablist" aria-label="Log source">
            <button
              type="button"
              role="tab"
              aria-selected={tab === 'backend'}
              className={`tab${tab === 'backend' ? ' is-active' : ''}`}
              onClick={() => setTab('backend')}
            >
              Vani backend
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={tab === 'engine'}
              className={`tab${tab === 'engine' ? ' is-active' : ''}`}
              onClick={() => setTab('engine')}
            >
              SIP engine
            </button>
          </div>

          <div className="row-12 wrap" style={{ flex: 1, justifyContent: 'flex-end' }}>
            <div className="search" style={{ maxWidth: 220, flex: '0 1 220px' }}>
              <Search size={14} />
              <input
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                placeholder="Filter logs"
                aria-label="Filter logs"
              />
            </div>
            <label className="log-follow">
              <input
                type="checkbox"
                checked={follow}
                onChange={(event) => setFollow(event.target.checked)}
              />
              Follow
            </label>
          </div>
        </div>

        {loading && !engineLogs && backendLogs.length === 0 ? (
          <div className="center-block">
            <Spinner size={20} />
            <span className="text-secondary">Loading logs…</span>
          </div>
        ) : tab === 'engine' ? (
          engineLines.filter(Boolean).length === 0 ? (
            <EmptyState
              icon={<ScrollText size={19} />}
              title={query ? 'No engine lines match' : 'No engine logs yet'}
              description={
                query
                  ? 'Try a different filter.'
                  : 'The SIP engine writes here once it starts registering.'
              }
            />
          ) : (
            <pre ref={preRef} className="log-view">
              {engineLines.filter(Boolean).join('\n')}
            </pre>
          )
        ) : filteredBackend.length === 0 ? (
          <EmptyState
            icon={<ScrollText size={19} />}
            title={query ? 'No backend lines match' : 'No backend logs yet'}
            description={query ? 'Try a different filter.' : 'Vani activity will appear here.'}
          />
        ) : (
          <div ref={listRef} className="log-view">
            {filteredBackend.map((entry, index) => (
              <div className="log-line" key={`${entry.time}-${index}`}>
                <span className="log-time">{new Date(entry.time).toLocaleTimeString()}</span>
                <span className="log-source">{entry.source}</span>
                <span className="log-message">{entry.message}</span>
              </div>
            ))}
          </div>
        )}
      </section>
    </div>
  )
}
