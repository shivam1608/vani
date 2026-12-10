---
layout: ../../layouts/Docs.astro
title: Quick start
description: Run Vani, connect a JioFiber line, and place your first programmable call.
---

Vani is a self-hosted SIP bridge for a JioFiber landline. It keeps the line registered, exposes a
Twilio-compatible REST API, and gives your code control over prompts, keypad input, and call audio.

## Before you start

- A JioFiber landline and its OTP flow.
- Docker with the Compose plugin.
- A host that can stay on your network. The dashboard and API listen on port `8080` by default.

The Jio credentials are entered through the dashboard and encrypted in the local SQLite store. They
are never written into `compose.yaml` or the SIP daemon environment.

## 1. Run the stack

```bash
git clone https://github.com/shivam1608/vani.git
cd vani
docker compose up -d --build
```

Open `http://localhost:8080` and finish the first-run setup. Vani asks for the Jio router address
and the OTP, then starts the SIP engine.

## 2. Connect the line

The dashboard shows the JioFiber identity and the registration state. Wait for **Registered** before
placing calls.

The SIP engine keeps the line alive. The Go media server registers as a local endpoint so it can
answer, play audio, collect DTMF, and stream media.

## 3. Copy the API credentials

Open **API keys** in the dashboard. The account card contains:

- **Account SID** — the `AC...` identifier used in every API path.
- **Auth token** — the Basic auth password.
- **API base** — for example `http://localhost:8080/v1`.

You can also create scoped API keys. A key uses an `SK...` SID and its own secret, and can be revoked
without changing the account token.

## 4. Place a call

```bash
BASE=http://localhost:8080
ACCOUNT_SID=ACxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx
AUTH_TOKEN=your_auth_token

curl -X POST "$BASE/v1/Accounts/$ACCOUNT_SID/Calls.json" \
  -u "$ACCOUNT_SID:$AUTH_TOKEN" \
  --data-urlencode "To=+919876543210" \
  --data-urlencode 'Twiml=<Response><Say voice="woman">Hello from Vani.</Say></Response>'
```

The call is queued immediately. The response contains the call `sid`; poll the call resource for its
current status:

```bash
curl "$BASE/v1/Accounts/$ACCOUNT_SID/Calls/CAxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx.json" \
  -u "$ACCOUNT_SID:$AUTH_TOKEN"
```

Use `Url` instead of `Twiml` when the instructions come from your own HTTP endpoint.

## 5. Answer an inbound call

Open **Routing → Inbound** and set the fallback or add a rule. Vani can POST the call parameters to
a TwiML URL, connect a media stream, or choose different destinations per caller.

If no inbound URL is configured, you can set a default inbound media stream instead. Without either,
inbound calls are answered with silence.

```xml
<Response>
  <Gather action="https://your-app.example/menu" numDigits="1" timeout="8">
    <Say voice="woman">Press 1 for sales. Press 2 for support.</Say>
  </Gather>
  <Say>No input received. Goodbye.</Say>
  <Hangup/>
</Response>
```

The action URL receives the standard call parameters plus `Digits`.

## Next steps

- [REST API reference](api/)
- [TwiML reference](twiml/)
- [Media Streams](media-streams/)
- [MCP for agents](mcp/)
