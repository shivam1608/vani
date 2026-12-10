---
layout: ../../layouts/Docs.astro
title: REST API
description: Twilio-compatible endpoints for calls, recordings, and account details.
---

Vani exposes a small Twilio-compatible API under `/v1`. Requests use HTTP Basic auth and accept
either form-encoded bodies or JSON.

## Base URL and auth

```bash
BASE=http://localhost:8080
ACCOUNT_SID=ACxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx
AUTH_TOKEN=your_auth_token
```

Use the account SID and auth token from the dashboard:

```bash
curl -u "$ACCOUNT_SID:$AUTH_TOKEN" "$BASE/v1/Accounts/$ACCOUNT_SID.json"
```

Or use a scoped API key:

```bash
API_KEY_SID=SKxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx
API_KEY_SECRET=your_key_secret

curl -u "$API_KEY_SID:$API_KEY_SECRET" "$BASE/v1/Accounts/$ACCOUNT_SID.json"
```

The `{accountSid}` in the path must match the authenticated account.

API keys need the `api` scope to use `/v1`. The `mcp` and `control` scopes are for the MCP endpoint.

## Endpoints

| Method | Path | Purpose |
| --- | --- | --- |
| `GET` | `/v1/Accounts/{accountSid}.json` | Account details |
| `GET` | `/v1/Accounts/{accountSid}/Calls.json` | List calls |
| `POST` | `/v1/Accounts/{accountSid}/Calls.json` | Create a call |
| `GET` | `/v1/Accounts/{accountSid}/Calls/{callSid}.json` | Get a call |
| `POST` | `/v1/Accounts/{accountSid}/Calls/{callSid}.json` | Update a live call |
| `GET` | `/v1/Accounts/{accountSid}/Calls/{callSid}/Recordings.json` | List recordings |

The `.json` suffix is optional.

## Create a call

```bash
curl -X POST "$BASE/v1/Accounts/$ACCOUNT_SID/Calls.json" \
  -u "$ACCOUNT_SID:$AUTH_TOKEN" \
  --data-urlencode "To=+919876543210" \
  --data-urlencode "From=+919876543210" \
  --data-urlencode 'Twiml=<Response><Say voice="woman">Hello from Vani.</Say></Response>'
```

### Parameters

| Parameter | Required | Description |
| --- | --- | --- |
| `To` | yes | Destination number. Must contain at least 3 digits. |
| `From` | no | Stored and echoed for compatibility. The Jio line is always used upstream. |
| `Twiml` | no | Inline TwiML to execute when the call is answered. |
| `Url` | no | URL that returns TwiML. Vani POSTs the call parameters to it. |
| `StreamUrl` | no | WebSocket URL for a default media stream. Vani extension. |
| `StatusCallback` | no | URL for call state callbacks. |
| `StatusCallbackMethod` | no | `POST` (default) or `GET`. |
| `Record` | no | `true` to record the caller side. |
| `SendDigits` | no | DTMF digits to send after the call is answered. |
| `Timeout` | no | Ring timeout in seconds. Default `60`, maximum `600`. |

If `Twiml`, `Url`, and `StreamUrl` are all omitted, Vani checks the rules configured in
**Routing → Outbound**, then uses that page's fallback action.

The call resource is returned with `201 Created`.

## Call resource

```json
{
  "sid": "CAxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx",
  "account_sid": "ACxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx",
  "to": "+919876543210",
  "from": "+919876543210",
  "status": "queued",
  "direction": "outbound-api",
  "api_version": "v1",
  "duration": "0",
  "date_created": "Sat, 05 Dec 2026 13:30:00 +0000",
  "uri": "/v1/Accounts/AC.../Calls/CA....json",
  "subresource_uris": {
    "recordings": "/v1/Accounts/AC.../Calls/CA.../Recordings.json"
  }
}
```

Statuses follow Twilio's vocabulary: `queued`, `initiated`, `ringing`, `in-progress`, `completed`,
`busy`, `failed`, `no-answer`, and `canceled`.

## List calls

```bash
curl -G "$BASE/v1/Accounts/$ACCOUNT_SID/Calls.json" \
  -u "$ACCOUNT_SID:$AUTH_TOKEN" \
  --data-urlencode "PageSize=20" \
  --data-urlencode "Status=completed"
```

| Query | Description |
| --- | --- |
| `PageSize` | Results per page, 1–1000. Default `50`. |
| `Page` | Zero-based page number. |
| `Status` | Filter by call status. |
| `Direction` | Filter by `inbound` or `outbound-api`. |
| `To` / `From` | Filter by number. |

## Update a live call

Hang up:

```bash
curl -X POST "$BASE/v1/Accounts/$ACCOUNT_SID/Calls/$CALL_SID.json" \
  -u "$ACCOUNT_SID:$AUTH_TOKEN" \
  --data-urlencode "Status=completed"
```

Replace the running instructions with a new document:

```bash
curl -X POST "$BASE/v1/Accounts/$ACCOUNT_SID/Calls/$CALL_SID.json" \
  -u "$ACCOUNT_SID:$AUTH_TOKEN" \
  --data-urlencode 'Twiml=<Response><Say>One moment.</Say></Response>'
```

Use `Url` instead of `Twiml` to fetch the new document. Updating a call cancels the previous TwiML
flow before the new one starts.

## Recordings

```bash
curl "$BASE/v1/Accounts/$ACCOUNT_SID/Calls/$CALL_SID/Recordings.json" \
  -u "$ACCOUNT_SID:$AUTH_TOKEN"
```

Recordings capture the caller side and are stored as WAV files in the `vani-data` volume. The
dashboard can play them from the call detail view.

## Errors

Errors use a Twilio-shaped body:

```json
{
  "code": 21211,
  "message": "To must contain a phone number",
  "status": 400,
  "more_info": "https://www.twilio.com/docs/errors/21211"
}
```

See [Errors & limits](../errors/) for the current codes.
