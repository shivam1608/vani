---
layout: ../../layouts/Docs.astro
title: MCP
description: Connect MCP-compatible agents to Vani call controls.
---

Vani exposes an **API-key-gated** MCP server at `/v1/mcp` using Streamable HTTP. It is disabled by
default.

## Enable MCP

1. Create or edit an API key on the **API keys** page.
2. Add the `mcp` scope for read tools. Add `control` for call and routing writes.
3. Open **MCP** in the dashboard sidebar and enable the endpoint.
4. Copy the client configuration.

The endpoint returns `404` while disabled. Every request needs an API key:

```http
Authorization: Bearer <API_KEY_SECRET>
```

Basic auth with the key SID and secret is also supported.

## Client configuration

```json
{
  "mcpServers": {
    "vani": {
      "url": "https://vani.example.com/v1/mcp",
      "headers": {
        "Authorization": "Bearer <API_KEY_SECRET>"
      }
    }
  }
}
```

The URL is the Vani origin plus `/v1/mcp`. Use your LAN, tailnet, or public HTTPS address.

## Scopes

| Scope | Access |
| --- | --- |
| `api` | Twilio-compatible REST API. |
| `mcp` | MCP read tools and call inspection. |
| `control` | Call control and routing writes. Also enables MCP. |

A key with only `mcp` can inspect calls and routes but cannot create, update, end, or route calls.

## Tools

| Tool | Purpose |
| --- | --- |
| `get_status` | Bridge registration, account, setup, and media status. |
| `list_calls` | Paginated call history with status, direction, number, and search filters. |
| `get_call` | One call with events, recordings, and live media details. |
| `list_active_calls` | Calls currently connected to the media server. |
| `wait_for_incoming_call` | Optional long-poll tool that returns when an inbound call starts ringing. |
| `send_dtmf` | Send keypad digits to an active call. Requires control. |
| `create_call` | Place an outbound call with TwiML, a TwiML URL, or a media stream. Requires control. |
| `update_call` | Redirect a live call or end it. Requires control. |
| `hangup_call` | Hang up a live call by Call SID. Requires control. |
| `list_recordings` | Recording metadata for a call. |
| `list_routes` | Inbound and outbound routing defaults and rules. |
| `test_route` | Show which rule would match a caller and dialed number. |
| `create_route` | Create an inbound or outbound rule. Requires control. |
| `update_route` | Update an existing rule. Requires control. |
| `delete_route` | Delete a rule. Requires control. |
| `set_route_default` | Set the fallback action. Requires control. |
| `set_route_bypass` | Enable or skip routing rules. Requires control. |
| `reorder_routes` | Change rule priority. Requires control. |

The incoming-call watcher is still a tool call, not an MCP push notification. Agents should call it
repeatedly to wait for the next inbound call.

Every tool can be enabled or disabled from the **Tools** table on the MCP page. Disabled tools are
removed from the MCP tool list.

## Security

- MCP is off by default.
- Keys are revoked from the API keys page.
- Revoking a key immediately removes its MCP access.
- `control` keys can create, end, and route calls. Treat them like account credentials.
