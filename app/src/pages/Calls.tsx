import { useCallback, useEffect, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import {
  ChevronLeft,
  ChevronRight,
  PhoneCall,
  PhoneIncoming,
  PhoneOff,
  PhoneOutgoing,
  Plus,
  Search,
} from 'lucide-react'
import {
  api,
  CallDetail,
  DashboardCall,
  displayNumber,
  duration,
  formatDate,
  formatDateShort,
  formatRelative,
  humanize,
  post,
} from '../api'
import {
  Button,
  callTone,
  CopyButton,
  EmptyState,
  Field,
  Modal,
  Notice,
  PageHeader,
  Pill,
  Spinner,
} from '../components/ui'

const statuses = [
  '',
  'queued',
  'initiated',
  'ringing',
  'in-progress',
  'completed',
  'busy',
  'failed',
  'no-answer',
  'canceled',
]

const activeStatuses = new Set(['queued', 'initiated', 'ringing', 'in-progress'])

export default function Calls() {
  const [calls, setCalls] = useState<DashboardCall[]>([])
  const [error, setError] = useState('')
  const [search, setSearch] = useState('')
  const [query, setQuery] = useState('')
  const [status, setStatus] = useState('')
  const [page, setPage] = useState(0)
  const [pageSize, setPageSize] = useState(25)
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(true)
  const [detail, setDetail] = useState<CallDetail | null>(null)
  const [detailError, setDetailError] = useState('')
  const [detailLoading, setDetailLoading] = useState(false)
  const [hangupBusy, setHangupBusy] = useState(false)
  const [showCreate, setShowCreate] = useState(false)
  const [params, setParams] = useSearchParams()
  const openSID = params.get('call')

  const load = useCallback(async () => {
    try {
      const queryParams = new URLSearchParams({
        limit: String(pageSize),
        offset: String(page * pageSize),
      })
      if (status) queryParams.set('status', status)
      if (query) queryParams.set('q', query)
      const data = await api<{
        calls: DashboardCall[]
        total: number
      }>(`/api/calls?${queryParams}`)
      const nextCalls = data.calls || []
      setCalls(nextCalls)
      setTotal(data.total || 0)
      setError('')
      if (nextCalls.length === 0 && page > 0) {
        setPage(0)
      }
    } catch (err: any) {
      setError(err.message || 'Could not load calls')
    } finally {
      setLoading(false)
    }
  }, [page, pageSize, query, status])

  useEffect(() => {
    setLoading(true)
    load()
    const timer = window.setInterval(load, 5000)
    return () => window.clearInterval(timer)
  }, [load])

  useEffect(() => {
    const next = search.trim()
    if (next === query) return
    const timer = window.setTimeout(() => {
      setQuery(next)
      setPage(0)
    }, 300)
    return () => window.clearTimeout(timer)
  }, [search, query])

  const openDetail = useCallback(async (sid: string) => {
    setDetailLoading(true)
    setDetailError('')
    try {
      setDetail(await api<CallDetail>(`/api/calls/${sid}`))
    } catch (err: any) {
      setDetailError(err.message || 'Could not load this call')
    } finally {
      setDetailLoading(false)
    }
  }, [])

  useEffect(() => {
    if (!openSID) {
      setDetail(null)
      return
    }
    setDetail(null)
    openDetail(openSID)
    const timer = window.setInterval(() => openDetail(openSID), 4000)
    return () => window.clearInterval(timer)
  }, [openSID, openDetail])

  const closeDetail = () => setParams({})

  const hangup = async (sid: string) => {
    setHangupBusy(true)
    try {
      await post(`/api/calls/${sid}/hangup`)
      await Promise.all([load(), openDetail(sid)])
    } catch (err: any) {
      setDetailError(err.message || 'Could not hang up the call')
    } finally {
      setHangupBusy(false)
    }
  }

  const detailActive = detail ? activeStatuses.has(detail.call.status) : false

  return (
    <div className="page">
      <PageHeader
        title="Calls"
        description="Inspect calls bridged between JioFiber and the Vani media pipeline."
        actions={
          <Button variant="primary" onClick={() => setShowCreate(true)}>
            <Plus size={15} />
            New call
          </Button>
        }
      />

      {error ? (
        <Notice
          tone="danger"
          action={
            <button type="button" className="link-btn" onClick={load}>
              Retry
            </button>
          }
        >
          {error}
        </Notice>
      ) : null}

      <div className="toolbar">
        <div className="search">
          <Search size={15} />
          <input
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            placeholder="Search by number or call SID"
            aria-label="Search calls"
          />
        </div>
        <select
          value={status}
          onChange={(event) => {
            setStatus(event.target.value)
            setPage(0)
          }}
          aria-label="Filter by status"
        >
          {statuses.map((value) => (
            <option key={value} value={value}>
              {value ? humanize(value) : 'All statuses'}
            </option>
          ))}
        </select>
        <span className="muted small" style={{ marginLeft: 'auto' }}>
          {total} {total === 1 ? 'call' : 'calls'}
        </span>
      </div>

      <section className="card">
        {loading ? (
          <>
            <div className="table-wrap">
              <table className="table">
                <tbody>
                  {[0, 1, 2, 3].map((row) => (
                    <tr className="skeleton-row" key={row}>
                      <td>
                        <div className="skeleton" style={{ width: 110 }} />
                      </td>
                      <td>
                        <div className="skeleton" style={{ width: 150 }} />
                      </td>
                      <td>
                        <div className="skeleton" style={{ width: 130 }} />
                      </td>
                      <td>
                        <div className="skeleton" style={{ width: 70 }} />
                      </td>
                      <td>
                        <div className="skeleton" style={{ width: 50 }} />
                      </td>
                      <td>
                        <div className="skeleton" style={{ width: 90 }} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <div className="call-mobile-list">
              {[0, 1, 2, 3].map((row) => (
                <div className="recent-row" key={row}>
                  <div
                    className="skeleton"
                    style={{ width: 28, height: 28, borderRadius: '50%' }}
                  />
                  <div className="recent-copy">
                    <div className="skeleton" style={{ width: 150 }} />
                    <div className="skeleton" style={{ width: 90, height: 10 }} />
                  </div>
                  <div className="skeleton" style={{ width: 64, height: 20, borderRadius: 999 }} />
                </div>
              ))}
            </div>
          </>
        ) : calls.length === 0 ? (
          <EmptyState
            icon={<PhoneOff size={19} />}
            title={search || status ? 'No calls match this view' : 'No calls yet'}
            description={
              search || status
                ? 'Change the search or status filter to see more activity.'
                : 'Place a test call or drive a call through the Twilio-compatible API.'
            }
            action={
              <Button variant="secondary" size="sm" onClick={() => setShowCreate(true)}>
                <PhoneCall size={14} />
                Make a call
              </Button>
            }
          />
        ) : (
          <>
            <div className="table-wrap table--calls">
              <table className="table">
                <thead>
                  <tr>
                    <th>Call</th>
                    <th>From</th>
                    <th>To</th>
                    <th>Status</th>
                    <th>Duration</th>
                    <th>Started</th>
                    <th aria-label="Open" />
                  </tr>
                </thead>
                <tbody>
                  {calls.map((call) => {
                    const inbound = call.direction === 'inbound'
                    return (
                      <tr
                        key={call.sid}
                        className="row-link"
                        tabIndex={0}
                        onClick={() => setParams({ call: call.sid })}
                        onKeyDown={(event) => {
                          if (event.key === 'Enter' || event.key === ' ') {
                            event.preventDefault()
                            setParams({ call: call.sid })
                          }
                        }}
                      >
                        <td>
                          <span className="direction-cell">
                            <span className={`direction-icon${inbound ? ' inbound' : ''}`}>
                              {inbound ? <PhoneIncoming size={14} /> : <PhoneOutgoing size={14} />}
                            </span>
                            <span className="cell-primary">{inbound ? 'Inbound' : 'Outbound'}</span>
                          </span>
                        </td>
                        <td className="cell-mono" title={call.from}>
                          {displayNumber(call.from)}
                        </td>
                        <td className="cell-mono" title={call.to}>
                          {displayNumber(call.to)}
                        </td>
                        <td>
                          <Pill tone={callTone(call.status)} dot>
                            {humanize(call.status)}
                          </Pill>
                        </td>
                        <td>{duration(call.duration)}</td>
                        <td className="muted nowrap">
                          {formatDateShort(call.started_at || call.created_at)}
                        </td>
                        <td className="right">
                          <ChevronRight size={15} className="muted" />
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
            <div className="call-mobile-list">
              {calls.map((call) => {
                const inbound = call.direction === 'inbound'
                const other = inbound ? call.from : call.to
                return (
                  <button
                    type="button"
                    className="recent-row"
                    key={call.sid}
                    onClick={() => setParams({ call: call.sid })}
                  >
                    <span className={`direction-icon${inbound ? ' inbound' : ''}`}>
                      {inbound ? <PhoneIncoming size={14} /> : <PhoneOutgoing size={14} />}
                    </span>
                    <span className="recent-copy">
                      <strong>{displayNumber(other)}</strong>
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
          </>
        )}
      </section>

      {total > 0 ? (
        <div className="pagination">
          <span className="muted small">
            Showing {page * pageSize + 1}–{Math.min(total, (page + 1) * pageSize)} of {total}
          </span>
          <div className="pagination-controls">
            <label className="pagination-size">
              <span>Per page</span>
              <select
                value={pageSize}
                onChange={(event) => {
                  setPageSize(Number(event.target.value))
                  setPage(0)
                }}
                aria-label="Calls per page"
              >
                {[10, 25, 50, 100].map((value) => (
                  <option value={value} key={value}>
                    {value}
                  </option>
                ))}
              </select>
            </label>
            <Button
              variant="secondary"
              size="sm"
              disabled={page === 0}
              onClick={() => setPage((value) => Math.max(0, value - 1))}
            >
              <ChevronLeft size={14} />
              Previous
            </Button>
            <span className="muted small nowrap">
              Page {page + 1} of {Math.max(1, Math.ceil(total / pageSize))}
            </span>
            <Button
              variant="secondary"
              size="sm"
              disabled={page + 1 >= Math.ceil(total / pageSize)}
              onClick={() => setPage((value) => value + 1)}
            >
              Next
              <ChevronRight size={14} />
            </Button>
          </div>
        </div>
      ) : null}

      <NewCallDialog
        open={showCreate}
        onClose={() => setShowCreate(false)}
        onCreated={(call) => {
          setShowCreate(false)
          setParams({ call: call.sid })
          load()
        }}
      />

      <Modal
        open={Boolean(openSID)}
        onClose={closeDetail}
        title="Call details"
        size="sheet"
        footer={
          detail ? (
            <>
              <Button variant="secondary" onClick={closeDetail}>
                Close
              </Button>
              {detailActive ? (
                <Button
                  variant="danger"
                  onClick={() => hangup(detail.call.sid)}
                  loading={hangupBusy}
                >
                  Hang up
                </Button>
              ) : null}
            </>
          ) : null
        }
      >
        {detailLoading && !detail ? (
          <div className="center-block">
            <Spinner size={20} />
            <span className="text-secondary">Loading call…</span>
          </div>
        ) : detailError ? (
          <Notice tone="danger">{detailError}</Notice>
        ) : detail ? (
          <div>
            <div className="call-detail-title">
              <Pill tone={callTone(detail.call.status)} dot>
                {humanize(detail.call.status)}
              </Pill>
              <Pill tone="neutral">
                {detail.call.direction === 'inbound' ? 'Inbound' : 'Outbound'}
              </Pill>
              {detail.call.record ? <Pill tone="info">Recording</Pill> : null}
            </div>
            <div className="call-sid">
              <code>{detail.call.sid}</code>
              <CopyButton value={detail.call.sid} label="Copy SID" />
            </div>

            {detail.call.error ? (
              <div style={{ marginTop: 14 }}>
                <Notice tone="danger">{detail.call.error}</Notice>
              </div>
            ) : null}

            <div className="detail-section">
              <div className="detail-grid">
                <div className="detail-item">
                  <div className="detail-label">From</div>
                  <div className="detail-value mono" title={detail.call.from}>
                    {displayNumber(detail.call.from)}
                  </div>
                </div>
                <div className="detail-item">
                  <div className="detail-label">To</div>
                  <div className="detail-value mono" title={detail.call.to}>
                    {displayNumber(detail.call.to)}
                  </div>
                </div>
                <div className="detail-item">
                  <div className="detail-label">Created</div>
                  <div className="detail-value">{formatDate(detail.call.created_at)}</div>
                </div>
                <div className="detail-item">
                  <div className="detail-label">Answered</div>
                  <div className="detail-value">{formatDate(detail.call.answered_at)}</div>
                </div>
                <div className="detail-item">
                  <div className="detail-label">Ended</div>
                  <div className="detail-value">{formatDate(detail.call.ended_at)}</div>
                </div>
                <div className="detail-item">
                  <div className="detail-label">Duration</div>
                  <div className="detail-value">{duration(detail.call.duration)}</div>
                </div>
              </div>
            </div>

            {detail.media?.active && detail.media.info ? (
              <div className="detail-section">
                <h3>Media</h3>
                <div className="media-info">
                  {Object.entries(detail.media.info).map(([key, value]) => (
                    <div key={key}>
                      {key.replaceAll('_', ' ')}: {String(value)}
                    </div>
                  ))}
                </div>
              </div>
            ) : null}

            {detail.recordings?.length ? (
              <div className="detail-section">
                <h3>Recordings</h3>
                {detail.recordings.map((recording) => (
                  <div className="recording-item" key={recording.SID}>
                    <div>
                      <div className="mono small">{recording.SID}</div>
                      <div className="muted small">{duration(recording.Duration)}</div>
                    </div>
                    <audio
                      controls
                      preload="none"
                      src={`/api/calls/${recording.CallSID}/recordings/${recording.SID}`}
                    />
                  </div>
                ))}
              </div>
            ) : null}

            <div className="detail-section">
              <h3>Events</h3>
              {detail.events.length === 0 ? (
                <p className="text-secondary small">No lifecycle events recorded yet.</p>
              ) : (
                <ul className="timeline">
                  {[...detail.events]
                    .sort((a, b) => a.ID - b.ID)
                    .map((event) => (
                      <li className="timeline-item" key={event.ID}>
                        <span className="timeline-dot" />
                        <div className="timeline-head">
                          <strong>{eventLabel(event.Kind)}</strong>
                          <span>{formatDateShort(event.Time)}</span>
                        </div>
                        {eventDetail(event) ? (
                          <div className="timeline-data">{eventDetail(event)}</div>
                        ) : null}
                      </li>
                    ))}
                </ul>
              )}
            </div>
          </div>
        ) : null}
      </Modal>
    </div>
  )
}

function NewCallDialog({
  open,
  onClose,
  onCreated,
}: {
  open: boolean
  onClose: () => void
  onCreated: (call: DashboardCall) => void
}) {
  const [to, setTo] = useState('')
  const [from, setFrom] = useState('')
  const [mode, setMode] = useState<'stream' | 'url' | 'twiml' | 'none'>('stream')
  const [streamUrl, setStreamUrl] = useState('')
  const [url, setUrl] = useState('')
  const [twiml, setTwiml] = useState('')
  const [record, setRecord] = useState(false)
  const [sendDigits, setSendDigits] = useState('')
  const [timeout, setTimeoutValue] = useState(60)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    if (!open) return
    setError('')
    setBusy(false)
  }, [open])

  const submit = async (event: React.FormEvent) => {
    event.preventDefault()
    if (!to.trim()) {
      setError('Enter a destination number.')
      return
    }
    setBusy(true)
    setError('')
    try {
      const call = await post<DashboardCall>('/api/calls', {
        to,
        from,
        url: mode === 'url' ? url : '',
        twiml: mode === 'twiml' ? twiml : '',
        stream_url: mode === 'stream' ? streamUrl : '',
        send_digits: sendDigits,
        record,
        timeout,
      })
      onCreated(call)
      setTo('')
      setFrom('')
      setStreamUrl('')
      setUrl('')
      setTwiml('')
      setSendDigits('')
      setRecord(false)
    } catch (err: any) {
      setError(err.message || 'Could not place the call')
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal
      open={open}
      onClose={onClose}
      title="New outbound call"
      description="Dial through the registered JioFiber line."
      size="md"
      footer={
        <>
          <Button variant="secondary" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" form="new-call-form" loading={busy}>
            {busy ? 'Placing call…' : 'Place call'}
          </Button>
        </>
      }
    >
      <form id="new-call-form" className="stack-16" onSubmit={submit}>
        {error ? <Notice tone="danger">{error}</Notice> : null}

        <div className="form-section">
          <div className="form-grid">
            <Field label="Destination" hint="Mobile or landline with country code.">
              <input
                value={to}
                onChange={(event) => setTo(event.target.value)}
                placeholder="+91 98765 43210"
                autoFocus
                inputMode="tel"
              />
            </Field>
            <Field label="Caller ID" hint="Optional. The Jio line is used upstream.">
              <input
                value={from}
                onChange={(event) => setFrom(event.target.value)}
                placeholder="Jio line"
              />
            </Field>
          </div>
        </div>

        <div className="form-section">
          <span className="form-section-title">After answer</span>
          <Field label="Instruction" hint="Choose what should handle the call audio.">
            <select value={mode} onChange={(event) => setMode(event.target.value as typeof mode)}>
              <option value="stream">Connect a media stream</option>
              <option value="url">Fetch TwiML from a URL</option>
              <option value="twiml">Use inline TwiML</option>
              <option value="none">No instructions</option>
            </select>
          </Field>
          {mode === 'stream' ? (
            <Field
              label="Media stream URL"
              hint="Vani opens this WebSocket and sends 8 kHz µ-law audio."
            >
              <input
                value={streamUrl}
                onChange={(event) => setStreamUrl(event.target.value)}
                placeholder="wss://example.com/audio"
              />
            </Field>
          ) : null}
          {mode === 'url' ? (
            <Field
              label="TwiML URL"
              hint="Vani POSTs call details and executes the TwiML response."
            >
              <input
                value={url}
                onChange={(event) => setUrl(event.target.value)}
                placeholder="https://example.com/twiml"
              />
            </Field>
          ) : null}
          {mode === 'twiml' ? (
            <Field
              label="Inline TwiML"
              hint="Supported verbs: Connect, Start, Play, Pause, Record, Hangup, Reject."
            >
              <textarea
                rows={5}
                value={twiml}
                onChange={(event) => setTwiml(event.target.value)}
                placeholder={
                  '<Response>\n  <Connect><Stream url="wss://example.com/audio" /></Connect>\n</Response>'
                }
              />
            </Field>
          ) : null}
        </div>

        <details className="advanced">
          <summary>Call options</summary>
          <div className="form-grid">
            <Field label="Send digits" hint="DTMF after the call connects.">
              <input
                value={sendDigits}
                onChange={(event) => setSendDigits(event.target.value)}
                placeholder="ww1234"
              />
            </Field>
            <Field label="Ring timeout" hint="Seconds before the call is canceled.">
              <input
                type="number"
                min={5}
                max={600}
                value={timeout}
                onChange={(event) => setTimeoutValue(Number(event.target.value))}
              />
            </Field>
            <label className="checkbox" style={{ gridColumn: '1 / -1' }}>
              <input
                type="checkbox"
                checked={record}
                onChange={(event) => setRecord(event.target.checked)}
              />
              Record caller audio for this call
            </label>
          </div>
        </details>
      </form>
    </Modal>
  )
}

function eventLabel(kind: string): string {
  switch (kind) {
    case 'dtmf':
      return 'DTMF'
    case 'call-state':
      return 'Call state'
    case 'incoming':
      return 'Incoming call'
    case 'recording':
      return 'Recording'
    default:
      return humanize(kind)
  }
}

function eventDetail(event: CallDetail['events'][number]): string {
  const data = event.Data || {}
  if (event.Kind === 'call-state' && data.from && data.to) {
    return `${humanize(String(data.from))} → ${humanize(String(data.to))}`
  }
  if (event.Kind === 'dtmf' && data.digit) {
    return `Digit ${data.digit}`
  }
  if (event.Kind === 'incoming' && data.from && data.to) {
    return `${displayNumber(String(data.from))} → ${displayNumber(String(data.to))}`
  }
  if (event.Kind === 'recording' && data.duration) {
    return `${data.duration}s recording saved`
  }
  return Object.keys(data).length ? JSON.stringify(data) : ''
}
