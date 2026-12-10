<p align="center">
  <img src="app/public/favicon.svg" width="88" height="88" alt="Vani logo" />
</p>

<h1 align="center">Vani</h1>

<p align="center">
  <strong>Self-hosted JioFiber SIP bridge with a Twilio-compatible voice API.</strong>
</p>

<p align="center">
  <a href="https://vani.shivzee.in/docs/"><img src="https://img.shields.io/badge/Docs-vani.shivzee.in-1f6feb?style=for-the-badge&logo=readthedocs&logoColor=white" alt="Documentation" /></a>
  <img src="https://img.shields.io/badge/Go-1.26-00ADD8?style=for-the-badge&logo=go&logoColor=white" alt="Go 1.26" />
  <img src="https://img.shields.io/badge/Docker-Compose-2496ED?style=for-the-badge&logo=docker&logoColor=white" alt="Docker Compose" />
  <img src="https://img.shields.io/badge/Twilio-compatible-F22F46?style=for-the-badge&logo=twilio&logoColor=white" alt="Twilio-compatible" />
  <a href="openapi.json"><img src="https://img.shields.io/badge/OpenAPI-3.0-6BA539?style=for-the-badge&logo=openapiinitiative&logoColor=white" alt="OpenAPI 3.0" /></a>
  <img src="https://img.shields.io/badge/License-MIT-yellow?style=for-the-badge" alt="MIT License" />
</p>

<p align="center">
  <a href="#quick-start">Quick start</a> ·
  <a href="#architecture">Architecture</a> ·
  <a href="#twilio-compatible-api">API</a> ·
  <a href="#call-routing">Routing</a> ·
  <a href="https://vani.shivzee.in/docs/">Docs</a>
</p>

Vani turns a single JioFiber line into a programmable SIP/voice endpoint:

- One-time OTP provisioning against the Jio router, owned by the backend.
- A native `jio-sipd` B2BUA (pjsua) for Jio IMS registration, AMR/AMR-WB, and SIP bridging.
- Route inbound calls to a softphone, TwiML/IVR, a media stream, another SIP URI, or reject them.
- A single `docker compose up` deployment on the JioFiber LAN.
- Example: calls from numbers starting with `91` ring the softphone; everyone else goes to an IVR or agent.

## Why?

I'm an engineer, and I was not going to pay for expensive Twilio phone numbers when I already pay for my JioFiber home connection. Vani turns the line I already have into a programmable voice endpoint I can build against. It started as a general self-hosted SIP experiment, but since I have JioFiber at home, I built it around the line and router I actually have. It is meant for educational purposes only; use it with a line you own and follow your provider's terms.

| Service | Status |
| --- | --- |
| JioFiber | Compatible |
| Other services | Not implemented |

## Upcoming

- [x] MCP server
- [ ] Node.js SDK
- [ ] Python SDK
- [ ] Better routing rules

## Architecture

```mermaid
flowchart TB
    Browser["Browser<br/>dashboard"] -->|HTTP :8080| Dashboard
    API["API client"] <-->|Twilio REST / callbacks| REST
    App["TwiML / Media Streams app"] <-->|HTTP / WSS| REST
    Softphone["Softphone / tailnet client"] <-->|SIP UDP :5061| Engine

    subgraph Host["Vani host · Docker host network"]
        subgraph Backend["Vani backend (Go)"]
            Dashboard["React dashboard<br/>embedded static build"]
            REST["Twilio-compatible REST<br/>status webhooks"]
            OTP["Jio OTP provisioner"]
            Store["Encrypted SQLite store<br/>AES-256-GCM"]
            Media["Media server<br/>SIP / RTP / Media Streams"]
            Control["Engine control client"]
        end

        subgraph EngineBox["jio-sipd (C++ / pjsua B2BUA)"]
            Engine["Jio IMS registration<br/>AMR-WB / AMR / PCMU / PCMA"]
        end
    end

    Dashboard --> REST
    REST <--> Store
    REST --> Media
    OTP --> Store
    Control <-->|Unix control socket| Engine
    Media <-->|RTP / loopback| Engine
    Engine -->|SIP/TLS| ONT["JioFiber ONT / IMS"]
```

## Quick start

Requirements: Docker Engine + Compose, a Linux host on the JioFiber LAN, and the Jio router reachable at `192.168.29.1`.

```bash
cp .env.example .env        # optional
docker compose up -d --build
```

Open **http://localhost:8080**.

The first-run wizard asks for:

1. An admin account for the dashboard.
2. The Jio router address and the OTP sent to your Jio mobile.
3. A moment while Vani fetches and encrypts the SIP credentials and starts the bridge.

The dashboard then shows the registration state and the Twilio-compatible Account SID / Auth Token.

> The SIP listener is **loopback-only** until you enable exposure from the Softphone page. This keeps the bridge private while still letting the internal media pipeline use it.

## Expose SIP to LAN / Tailscale

Go to **Softphone → Enable softphones over network**.

- Vani generates a local SIP username/password and requires digest auth.
- The engine binds UDP `5061` on all interfaces.
- LAN, `localhost`, and tailnet clients can coexist: the engine rewrites SDP and Contact per destination using the kernel routing table.
- Configure your softphone with any non-loopback address shown on the page:

| Setting | Value |
|---|---|
| Server | `<address>:5061` |
| Transport | UDP |
| Username / password | the local SIP credentials shown in the dashboard |
| Codecs | AMR-WB, AMR, PCMU, PCMA, G.722 |
| DTMF | RFC 4733 |

Firewall: allow UDP `5061` and the pjsua RTP range (default `4000-4050`) from your softphone or tailnet. Do not expose these ports to the public internet.

## Twilio-compatible API

Use HTTP Basic auth with the **Account SID + Auth Token**, or create a scoped API key (`SK...`) on the API keys page. Keys can grant `api`, `mcp`, and `control` access.

Base path: `/v1`

```bash
curl -X POST http://localhost:8080/v1/Accounts/$ACCOUNT_SID/Calls.json \
  -u "$ACCOUNT_SID:$AUTH_TOKEN" \
  --data-urlencode "To=+919876543210" \
  --data-urlencode "From=+919876543210" \
  --data-urlencode 'Twiml=<Response><Connect><Stream url="wss://example.com/audio" /></Connect></Response>'
```

Implemented resources:

| Method | Path |
|---|---|
| `GET` | `/Accounts/{sid}.json` |
| `POST` | `/Accounts/{sid}/Calls.json` |
| `GET` | `/Accounts/{sid}/Calls.json` |
| `GET` | `/Accounts/{sid}/Calls/{callSid}.json` |
| `POST` | `/Accounts/{sid}/Calls/{callSid}.json` |
| `GET` | `/Accounts/{sid}/Calls/{callSid}/Recordings.json` |

Create-call parameters: `To`, `From`, `Url`, `Twiml`, `StatusCallback`, `StatusCallbackMethod`, `Record`, `SendDigits`, `Timeout`, plus the Vani extension `StreamUrl`.

`From` is stored and echoed for Twilio compatibility; the outbound call always uses the registered Jio line identity. `To` must contain a phone number (3+ digits).

Update a live call with `Status=completed|canceled`, or redirect it with `Twiml` / `Url`.

Supported TwiML subset:

- `<Connect><Stream url="wss://..." /></Connect>` — bidirectional media takeover
- `<Start><Stream url="wss://..." /></Start>` — one-way audio to your WebSocket
- `<Say language="en-US" voice="woman" loop="1">...</Say>` — local TTS via Piper (`man`/`woman` select the bundled English voices)
- `<Play>` — 8 kHz WAV (PCM16 or mu-law)
- `<Pause length="..."/>`
- `<Record>` — caller-side WAV recording
- `<Gather>` — DTMF input with `action`, `method`, `numDigits`, `finishOnKey`, `timeout`, and `actionOnEmptyResult`; supports nested `<Say>`, `<Play>`, and `<Pause>`
- `<Redirect method="GET|POST">...</Redirect>` — continue with another TwiML document
- `<Hangup/>`, `<Reject reason="..."/>`

Not implemented yet: `<Dial>` and speech recognition (`<Gather input="speech">`).

### IVR example

```xml
<Response>
  <Gather action="https://example.com/menu" numDigits="1" timeout="6">
    <Say voice="woman">Press 1 for sales. Press 2 for support.</Say>
  </Gather>
  <Say>We did not receive any input. Goodbye.</Say>
  <Hangup/>
</Response>
```

The action URL receives the standard call parameters plus `Digits`. Relative action and redirect URLs resolve against the TwiML document URL.

### Text to speech

`<Say>` uses Piper voices bundled in the backend image:

- `voice="man"` → `en_US-ryan-low`
- `voice="woman"` → `en_US-lessac-low`

Synthesis is cached in `/data/tts-cache` as µ-law, so repeated prompts — menus,
greetings, IVR prompts — use no synthesis CPU after the first call. Only the
English low models are bundled.

### Media Streams

Vani connects to your WSS URL and speaks Twilio's Media Streams protocol:

- `connected` + `start` handshake
- `media` events with base64 `audio/x-mulaw`, 8 kHz, 20 ms frames
- `mark` / `clear` / `stop`
- Send `media` frames back to the WebSocket to play audio to the caller (`<Connect>` only)

### Webhooks

`StatusCallback` receives form-encoded call events (`queued`, `initiated`, `ringing`, `in-progress`, `completed`, `busy`, `failed`, `no-answer`, `canceled`) with `CallSid`, `AccountSid`, `From`, `To`, `Direction`, `CallDuration`, and `Timestamp`.

Status callbacks include `X-Twilio-Signature` (HMAC-SHA1) using the account auth token, so your app can validate them exactly like Twilio.

## Call routing

The dashboard has **Routing → Inbound** and **Routing → Outbound** pages. Each direction has a
fallback action and an ordered list of rules.

- Routing is bypassed by default. Adding the first rule enables it.
- Rules match the caller number, the dialed number, or both, using exact, prefix, or regex matching.
- The first enabled match wins.
- Actions: use the fallback, connect a media stream, fetch a TwiML URL, execute inline TwiML,
  forward an inbound call to another SIP server, ring the registered softphone, or reject the call.
- The inbound fallback can also ring the registered softphone when no rule matches.
- Explicit `Twiml`, `Url`, or `StreamUrl` instructions on an outbound API call always take priority
  over routing rules.

See the in-app routing pages for a simulator that shows which rule would match.

## MCP

Vani exposes an API-key-gated **Streamable HTTP** MCP endpoint at `/v1/mcp`. Enable it from **MCP** in the dashboard, create an API key with the `mcp` scope (and `control` for call/routing writes), and configure clients with:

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

Exposed tools cover bridge status, call history, active calls, call creation and updates, hangup, DTMF, recordings, routing rules and rule writes, route testing, and an optional long-poll incoming-call watcher. Every tool can be enabled or disabled individually from the MCP Tools list. The endpoint returns 404 while MCP is disabled.

Scopes: `api` for the Twilio-compatible API, `mcp` for MCP reads, and `control` for call/routing writes.

## Examples

- `examples/wss-robot` — Media Streams endpoint with a robot prompt, WAV recording, and a TwiML
  endpoint.
- `examples/twiml-ivr` — Press-1/press-2 IVR with timeout, repeat, optional media streams, and
  caller-side recording.

## OpenAPI

The public Twilio-compatible API is described by an OpenAPI 3.0 document in
[`openapi.json`](openapi.json). It covers account credentials, calls, call updates,
recording listings, pagination, errors, and Basic auth.

## Configuration

Copy `.env.example` to `.env` for Compose overrides. The important values:

| Variable | Meaning |
|---|---|
| `VANI_ADDR` | Dashboard/API listen address (default `:8080`) |
| `VANI_MASTER_KEY` | Optional 32-byte/hex/base64 key for the encrypted store |
| `VANI_SETUP_TOKEN` | Optional one-time token required by first-run setup |
| `VANI_PUBLIC_BASE_URL` | Optional public origin; the dashboard Runtime tab can override it |
| `VANI_SECURE_COOKIES` | Set `true` behind HTTPS |
| `VANI_RTP_MIN` / `VANI_RTP_MAX` | Media-server RTP range (default `41000-41200`) |
| `VANI_PIPER_BIN` | Piper binary (default `/opt/piper/piper`, bundled in the image) |
| `VANI_PIPER_DATA` | Piper phoneme data (default `/opt/piper/espeak-ng-data`) |
| `VANI_TTS_MODEL_MAN` | Male English voice model (default `en_US-ryan-low`) |
| `VANI_TTS_MODEL_WOMAN` | Female English voice model (default `en_US-lessac-low`) |
| `VANI_TTS_CACHE_DIR` | Cached µ-law output directory (default `/data/tts-cache`) |

Runtime data lives in the `vani-data` volume:

- `vani.db` — accounts, API keys, call history, encrypted Jio credentials
- `master.key` — auto-generated encryption key (unless `VANI_MASTER_KEY` is set)
- `recordings/` — WAV recordings

**Back up `master.key`.** Without it, the encrypted Jio credentials cannot be recovered.

The shared `sip-run` volume carries the `jio-sipd` control socket only; the SIP daemon never stores credentials.

## Security notes

- Jio credentials are encrypted at rest with AES-256-GCM and only pushed to `jio-sipd` over a mode-0600 Unix socket. `sipd` keeps the config in memory and passes it to the engine via environment variables; it never writes it to disk.
- Dashboard passwords use Argon2id; API secrets are stored hashed (the secret is shown once).
- SIP exposure requires local digest auth; the engine refuses to bind non-loopback without it.
- The Jio router uses a self-signed certificate, so the provisioning and registration TLS paths do not verify the certificate. This is a LAN-only trust model.
- Do not expose UDP 5061 or the RTP range to the internet without your own TLS/SBC layer.
- The dashboard/API listens on `:8080` by default. Bind it to a private interface with `VANI_ADDR=127.0.0.1:8080` (or a reverse proxy/tunnel) and set `VANI_SETUP_TOKEN` if the instance is reachable before setup completes.

## Development

```bash
# Terminal 1 — API/dashboard backend
cd backend && go run ./cmd/vanid

# Terminal 2 — dashboard dev server (proxies /api and /v1 to :8080)
cd app && npm install && npm run dev

# Build the SIP daemon natively (Ubuntu deps) or through Docker
make -C sipd
# or: docker compose build sipd
```

Useful targets:

```bash
make check     # go vet + production dashboard build
make build     # bin/vanid + app/dist
make site      # build the standalone Astro site into web/dist
make docker    # build both runtime images
make up        # docker compose up -d --build
```

## Layout

```text
backend/        Go control plane, media engine, Twilio API, encrypted store
app/            Vite + React dashboard (embedded in the backend image)
web/            Astro landing page + API docs (standalone static site)
.github/        GitHub Pages deployment workflow
sipd/           backend-managed jio-sipd daemon + pjsua B2BUA
compose.yaml    host-network deployment (sipd + vani)
```

## Static site

The `web/` folder is a standalone Astro site for the landing page and API reference. It is **not**
part of the Compose stack and is not copied into the Vani backend image. Build it with:

```bash
make site
# output: web/dist/
```

Deploy `web/dist/` to any static host (Cloudflare Pages, Netlify, GitHub Pages, nginx). Set
`SITE_URL` at build time to emit the correct canonical URLs and sitemap entries:

```bash
SITE_URL=https://vani.example.com npm --prefix web run build
```

For a GitHub Pages project site, include the repository base path:

```bash
SITE_URL=https://<user>.github.io BASE_PATH=/vani/ npm --prefix web run build
```

Publish `web/dist/` as-is. The build includes `.nojekyll` so Astro's `_astro/` assets are served by
GitHub Pages.

For the custom domain `vani.shivzee.in`, `web/public/CNAME` and
`.github/workflows/pages.yml` are included. The workflow builds with
`SITE_URL=https://vani.shivzee.in BASE_PATH=/` and deploys to Pages. Point the `vani` DNS record at
`shivam1608.github.io`, then set the custom domain and enable HTTPS in the repository Pages settings.

## Limitations

- Single Jio line per deployment; multiple API keys are supported.
- Recordings currently capture the caller side only.
- `<Dial>`, speech recognition, and conference TwiML verbs are not implemented.
- The media server speaks G.711 toward the SIP daemon; Jio-side AMR transcoding happens in pjsua.

## License

MIT for the original project code. pjproject is GPLv2; a binary linking it is a GPLv2 combined work. See `sipd/LICENSE` and the upstream pjproject license.

## Support

<p align="center">
  If Vani is useful to you, you can support development with a coffee.
</p>

<p align="center">
  <a href="https://buymeacoffee.com/shivzee">
    <img src="https://img.shields.io/badge/Buy%20Me%20a%20Coffee-FFDD00?style=for-the-badge&logo=buy-me-a-coffee&logoColor=black" alt="Buy Me a Coffee" />
  </a>
</p>

<p align="center">
  <sub>Built by <a href="https://github.com/shivam1608">shivam1608</a> · <a href="https://vani.shivzee.in">vani.shivzee.in</a></sub>
</p>

