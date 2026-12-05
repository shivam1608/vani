# WSS robot example

A small, self-contained Vani Media Streams example:

- Serves a TwiML endpoint that connects the call to a WebSocket
- Sends a robot prompt to the caller
- Records the caller's audio to a WAV file
- Uses Vani's `<Record/>` verb so the call also appears in the dashboard recordings

## Requirements

- Node.js 18+
- Vani reachable from this machine (or this machine reachable from Vani)
- Piper and `ffmpeg` only if you want to regenerate `robot.ulaw`

## Run

```bash
cd examples/wss-robot
npm install
PUBLIC_WS_URL=ws://192.168.29.25:3000/stream PORT=3000 npm start
```

Replace `192.168.29.25` with the machine's LAN or Tailscale address. If Vani runs on
the same host, you can omit `PUBLIC_WS_URL`; the TwiML endpoint will use the
request's Host header.

The server prints:

```text
[wss-robot] HTTP 0.0.0.0:3000
[wss-robot] TwiML: http://127.0.0.1:3000/twiml
[wss-robot] WebSocket: ws://<host>:3000/stream
```

## Configure Vani

### Inbound fallback or rule

Use **Routing → Inbound**, set the fallback to **TwiML URL**, and enter:

```text
http://<this-host>:3000/twiml
```

Or add an inbound rule with action **TwiML URL** and that URL.

### Inline TwiML

If you prefer inline TwiML in a routing rule:

```xml
<Response>
  <Connect>
    <Stream url="ws://192.168.29.25:3000/stream" />
  </Connect>
  <Record />
</Response>
```

The URL must be reachable from the Vani host.

## What happens

1. Vani posts the call parameters to `/twiml`.
2. The TwiML connects the call to `/stream` and starts a Vani recording.
3. The example waits one second, then plays `robot.ulaw` to the caller.
4. Caller audio is written to `recordings/<callSid>.wav` as 8 kHz mono PCM16.
5. The dashboard's Calls page also has Vani's caller-side recording.

## Recording details

The example records the caller side of the WebSocket audio, not the robot
playback. Files are normal PCM16 WAVs and can be opened by any audio player:

```bash
ls -l recordings/
```

## Regenerate the robot prompt

```bash
./generate-robot.sh
```

This uses Piper (`PIPER_BIN`, `PIPER_DATA`, `PIPER_MODEL`) and `ffmpeg` to rebuild
`robot.ulaw`. The checked-in file is already generated with the bundled Lessac low
voice, so this is optional.

If you run it on the Vani host, the defaults point at `/opt/piper` inside the
container. Run it inside the container, or set the three environment variables.

## Notes

- `ws://` is fine on a trusted LAN or tailnet. Use a TLS reverse proxy and
  `wss://` if the stream crosses an untrusted network.
- Vani accepts `ws://` and `wss://` stream URLs.
- The example does not use any external cloud service; the robot voice is
  generated locally.
