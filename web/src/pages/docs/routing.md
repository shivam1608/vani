---
layout: ../../layouts/Docs.astro
title: Call routing
description: Route inbound and outbound calls with priority-ordered rules.
---

Routing is configured from **Routing → Inbound** and **Routing → Outbound** in the dashboard. Rules
are evaluated top to bottom and the first enabled match wins.

## Bypass by default

Routing is bypassed until you enable it. A new installation has no rules, so calls use the existing
fallback behavior.

- **Apply routing rules** off → rules are skipped.
- **Apply routing rules** on → rules are evaluated.
- Adding the first rule turns routing on automatically.
- Deleting the last rule turns routing back off.

The fallback for each direction can be:

- **Pass** — no routing override.
- **TwiML URL** — fetch a TwiML document.
- **Media stream** — connect a WebSocket media stream.
- **Ring softphone** — inbound only; ring the currently registered softphone when no rule matches.

For inbound calls, Pass with no fallback answers with silence. For outbound calls, Pass uses the
call's own `Twiml` / `Url` / `StreamUrl`, then the configured fallback.

## Rule matching

Each rule can match:

| Field | Modes |
| --- | --- |
| Caller number | Any, is exactly, starts with, matches regex |
| Dialed number | Any, is exactly, starts with, matches regex |

If both fields are set, both must match. Phone numbers are normalized by removing spaces, dashes,
and parentheses; a leading `+` is kept. Regex rules match the raw number string, so escape `+` as
`\+`.

Rules run in priority order. Use the up/down controls on the Inbound or Outbound page to reorder
them.

## Actions

| Action | Result |
| --- | --- |
| Use default action | Continue to the direction fallback. |
| Connect media stream | Apply `<Connect><Stream>` with the configured `wss://` URL. |
| Fetch TwiML URL | POST call parameters and execute the returned TwiML. |
| Inline TwiML | Execute the TwiML stored in the rule. |
| Forward to SIP URI | Dial a SIP server and bridge the inbound call audio. Inbound only; UDP and unauthenticated INVITEs. |
| Ring softphone | Ring the currently registered softphone and bridge the call audio. No TwiML or media stream is started. Inbound only. |
| Reject call | Reject inbound calls or block outbound calls before dialing. |

## Outbound precedence

Explicit instructions on the API call always win:

1. `Twiml`, `Url`, or `StreamUrl` from the Create Call request.
2. Matching outbound routing rule.
3. Outbound fallback.
4. No instructions → silence.

This keeps the Twilio-compatible API deterministic. A rule edit never changes a call that already
has explicit instructions.

## Testing

Each page has a **Test routing** panel. Enter a caller and dialed number to see which rule would
match and what action would run. The test does not place a call.

## Example

```text
Rule 1: VIP callers
  Caller starts with +9198
  → Connect media stream wss://agent.example/audio

Rule 2: Unknown callers
  Caller is any
  → Fetch TwiML URL https://your-app.example/ivr
```

If the fallback is set to Pass, calls that match no rule are answered with silence.

Matched rules are recorded in the call timeline as a **Routing** event.

SIP forwarding targets must be reachable from the Vani host over UDP and must accept unauthenticated
INVITEs. G.711 (PCMU/PCMA) is used on the target leg.

Examples in the repository:

- `examples/wss-robot` — WebSocket media stream with a robot prompt and caller recording.
- `examples/twiml-ivr` — press-1/press-2 IVR with timeout, repeat, and optional media streams.
