---
layout: ../../layouts/Docs.astro
title: Errors & limits
description: HTTP status codes, Twilio-shaped error payloads, and current limits.
---

## Error body

```json
{
  "code": 21211,
  "message": "To must contain a phone number",
  "status": 400,
  "more_info": "https://www.twilio.com/docs/errors/21211"
}
```

## Codes

| HTTP | Code | Meaning |
| --- | --- | --- |
| `400` | `20001` | Invalid form data or request body. |
| `400` | `21211` | The `To` value is missing or not dialable. |
| `400` | `21220` | The requested call update is invalid. |
| `401` | `20003` | Missing or incorrect Basic auth credentials. |
| `404` | `20404` | Account or call not found. |
| `500` | `20500` | Internal server error. |

## Current limits

- One JioFiber line per Vani instance. Concurrent call capacity depends on the line and the Jio IMS
  core.
- API keys are independent of the account token and can be revoked from the dashboard.
- Recordings capture the caller side only.
- `<Dial>`, speech recognition, and conference TwiML verbs are not implemented.
- The API does not currently apply rate limits. Put Vani behind your own reverse proxy if it is
  reachable from an untrusted network.

## Debugging a call

The dashboard keeps a call record with lifecycle events and media details. If a call connects but
audio is missing, check:

1. The Jio line is **Registered**.
2. The TwiML document returned a supported verb.
3. The media stream URL is reachable from the Vani host.
4. RTP ports `41000–41200` are free.

The **Logs** page separates Vani backend logs from the SIP engine output.
