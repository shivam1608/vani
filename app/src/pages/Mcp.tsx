import { useCallback, useEffect, useMemo, useState } from 'react'
import { Bot, KeyRound, RefreshCw, ShieldCheck, Terminal } from 'lucide-react'
import { Link } from 'react-router-dom'
import {
  ClaudeLogo,
  CursorLogo,
  MCPLogo,
  OpenClawLogo,
  OpenCodeLogo,
} from '../components/AgentLogos'
import { api, MCPState, put } from '../api'
import {
  Button,
  CopyButton,
  Notice,
  PageHeader,
  Pill,
  Switch,
} from '../components/ui'

function clientConfig(endpoint: string) {
  return JSON.stringify(
    {
      mcpServers: {
        vani: {
          url: endpoint,
          headers: {
            Authorization: 'Bearer <API_KEY_SECRET>',
          },
        },
      },
    },
    null,
    2,
  )
}

const agentClients = [
  { name: 'OpenCode', logo: OpenCodeLogo },
  { name: 'OpenClaw', logo: OpenClawLogo },
  { name: 'Claude', logo: ClaudeLogo },
  { name: 'Cursor', logo: CursorLogo },
  { name: 'Other MCP clients', logo: MCPLogo },
]

export default function MCP() {
  const [state, setState] = useState<MCPState | null>(null)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [busy, setBusy] = useState('')

  const load = useCallback(async () => {
    try {
      setState(await api<MCPState>('/api/mcp/settings'))
      setError('')
    } catch (err: any) {
      setError(err.message || 'Could not load MCP settings')
    }
  }, [])

  useEffect(() => {
    load()
  }, [load])

  const endpoint = useMemo(() => {
    if (!state) return ''
    return `${window.location.origin}${state.endpoint}`
  }, [state])

  const config = useMemo(() => clientConfig(endpoint), [endpoint])

  const update = async (body: { enabled?: boolean; tools?: Record<string, boolean> }) => {
    setBusy(body.tools ? 'tools' : 'enabled')
    setError('')
    setNotice('')
    try {
      setState(await put<MCPState>('/api/mcp/settings', body))
      setNotice('MCP settings saved.')
    } catch (err: any) {
      setError(err.message || 'Could not update MCP')
    } finally {
      setBusy('')
    }
  }

  if (!state) {
    return (
      <div className="page">
        <PageHeader title="MCP" description="Expose Vani call tools to MCP-compatible agents." />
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
        title="MCP"
        description="Expose Vani call tools to MCP-compatible agents."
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
        <section className="card mcp-server-card">
          <div className="mcp-server-head">
            <div className="mcp-server-title">
              <span className="mcp-server-icon" aria-hidden="true">
                <Bot size={18} />
              </span>
              <div>
                <h2>MCP server</h2>
                <p>API-key authenticated Streamable HTTP endpoint for agent clients.</p>
              </div>
            </div>
            <div className="row-8">
              {busy === 'enabled' ? <span className="muted small">Applying…</span> : null}
              <span className="switch-label">Enable MCP</span>
              <Switch
                checked={state.enabled}
                onChange={(enabled) => update({ enabled })}
                disabled={Boolean(busy)}
                label="Enable MCP"
              />
            </div>
          </div>
        </section>

        {state.enabled ? (
          <>
            <section className="card mcp-connect">
              <div className="mcp-connect-pane mcp-connect-pane--auth">
                <div className="mcp-pane-head">
                  <div>
                    <span className="mcp-pane-icon">
                      <KeyRound size={15} />
                    </span>
                    <h2>Connection</h2>
                    <p>Point an MCP client at this endpoint and authenticate with an API key.</p>
                  </div>
                </div>

                <div className="mcp-endpoint">
                  <code>{endpoint}</code>
                  <CopyButton value={endpoint} label="Copy" />
                </div>

                <div className="mcp-detail">
                  <span className="mcp-detail-label">
                    <ShieldCheck size={13} />
                    Authentication
                  </span>
                  <p>
                    <code>Authorization: Bearer &lt;API_KEY_SECRET&gt;</code>
                    <br />
                    Basic auth with the key SID and secret also works.
                  </p>
                </div>

                <div className="mcp-detail">
                  <span className="mcp-detail-label">Scopes</span>
                  <div className="row-8 wrap">
                    <Pill tone="neutral">mcp · read</Pill>
                    <Pill tone="warning">control · call + routing writes</Pill>
                  </div>
                </div>

                <div className="mcp-pane-foot">
                  <Link className="btn btn--secondary btn--sm" to="/keys">
                    <KeyRound size={13} />
                    Manage API keys
                  </Link>
                </div>
              </div>

              <div className="mcp-connect-pane mcp-connect-pane--config">
                <div className="mcp-pane-head mcp-pane-head--split">
                  <div>
                    <span className="mcp-pane-icon mcp-pane-icon--dark">
                      <Terminal size={15} />
                    </span>
                    <h2>Client config</h2>
                    <p>Paste this into your MCP client and replace the key placeholder.</p>
                  </div>
                  <CopyButton value={config} label="Copy config" />
                </div>
                <pre className="mcp-code">{config}</pre>
              </div>
            </section>

            <section className="card">
              <div className="card-head">
                <div>
                  <h2>Tools</h2>
                  <p>Read tools require `mcp`; call and routing writes require `control`.</p>
                </div>
                <Bot size={16} className="muted" />
              </div>
              <div className="table-wrap">
                <table className="table">
                  <thead>
                    <tr>
                      <th>Tool</th>
                      <th>Description</th>
                      <th>Access</th>
                      <th>Enabled</th>
                    </tr>
                  </thead>
                  <tbody>
                    {state.tools.map((tool) => (
                      <tr key={tool.name}>
                        <td>
                          <div className="stack-8">
                            <strong className="mono small">{tool.name}</strong>
                            <span className="muted small">{tool.title}</span>
                          </div>
                        </td>
                        <td className="text-secondary small">{tool.description}</td>
                        <td>
                          <Pill tone={tool.control_only ? 'warning' : 'neutral'}>
                            {tool.control_only ? 'Control' : 'Read-only'}
                          </Pill>
                        </td>
                        <td>
                          <Switch
                            checked={tool.enabled}
                            onChange={(enabled) =>
                              update({ tools: { [tool.name]: enabled } })
                            }
                            disabled={Boolean(busy)}
                            label={`Enable ${tool.name}`}
                          />
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </section>
          </>
        ) : null}

        <section className="softphone-recommend" aria-labelledby="mcp-agents">
          <div className="softphone-recommend-head">
            <h2 id="mcp-agents">Use with agents or connectors</h2>
            <p>MCP-compatible clients that can connect over Streamable HTTP.</p>
          </div>
          <div className="softphone-os-grid">
            {agentClients.map((agent) => {
              const AgentLogo = agent.logo
              return (
                <div className="softphone-os" key={agent.name}>
                  <span className="softphone-os-logo">
                    <AgentLogo />
                  </span>
                  <span className="softphone-os-name">{agent.name}</span>
                  <span className="softphone-links muted small">MCP client</span>
                </div>
              )
            })}
          </div>
        </section>
      </div>
    </div>
  )
}
