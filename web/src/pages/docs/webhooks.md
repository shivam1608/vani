---
layout: ../../layouts/Docs.astro
title: Webhooks
description: Receive Twilio-style call status callbacks and verify the request signature.
---

Set `StatusCallback` when creating a call to receive state changes. Vani sends one form-encoded
request per state change.

```bash
curl -X POST "$BASE/v1/Accounts/$ACCOUNT_SID/Calls.json" \
  -u "$ACCOUNT_SID:$AUTH_TOKEN" \
  --data-urlencode "To=+919876543210" \
  --data-urlencode "StatusCallback=https://your-app.example/call-events" \
  --data-urlencode 'Twiml=<Response><Say>Hello.</Say></Response>'
```

## Events

The callback fires for `queued`, `initiated`, `ringing`, `in-progress`, `completed`, `busy`,
`failed`, `no-answer`, and `canceled`.

## Parameters

| Parameter | Description |
| --- | --- |
| `CallSid` | Call identifier. |
| `AccountSid` | Account identifier. |
| `From` | Caller number or stored `From` value. |
| `To` | Destination number. |
| `CallStatus` | Current status. |
| `Direction` | `inbound` or `outbound-api`. |
| `ApiVersion` | `v1`. |
| `CallDuration` | Duration in seconds. |
| `Timestamp` | RFC 1123 timestamp. |

Use `StatusCallbackMethod` to choose `POST` (default) or `GET`. For `GET`, the parameters are added
to the query string.

## Signature

POST callbacks include `X-Twilio-Signature`, an HMAC-SHA1 of the callback URL and sorted parameters,
base64-encoded with the account auth token.

The signed string is:

```text
URL + sorted(Key + Value for every parameter)
```

For GET callbacks, only the final URL is signed; the query string is already part of it.

### Verify in Node.js

```js
import crypto from 'node:crypto'

function validSignature(url, params, token, signature) {
  const payload = Object.keys(params)
    .sort()
    .reduce((acc, key) => acc + key + params[key], url)
  const expected = crypto.createHmac('sha1', token).update(payload).digest('base64')
  return crypto.timingSafeEqual(Buffer.from(expected), Buffer.from(signature))
}
```

Use the callback URL as it was requested, including its scheme and host. The account auth token is
the signing key.

## Delivery

Vani sends the callback once per state change. Return any `2xx` response to acknowledge it. A
non-2xx response is logged, but not retried.
