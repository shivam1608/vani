---
layout: ../../layouts/Docs.astro
title: Media Streams
description: Send call audio to your own WebSocket with Twilio's Media Streams message format.
---

`<Connect><Stream>` opens a WebSocket to your application and hands the call audio to it. `<Start>`
sends audio without returning audio to the caller.

## TwiML

```xml
<Response>
  <Connect>
    <Stream url="wss://your-app.example/audio">
      <Parameter name="agent" value="support"/>
    </Stream>
  </Connect>
</Response>
```

The optional `<Parameter>` values arrive in the `start` event as `customParameters`.

## Handshake

Vani sends two JSON messages immediately after connecting:

```json
{
  "event": "connected",
  "protocol": "Call",
  "version": "1.0.0"
}
```

```json
{
  "event": "start",
  "sequenceNumber": "1",
  "streamSid": "MZ...",
  "start": {
    "streamSid": "MZ...",
    "accountSid": "AC...",
    "callSid": "CA...",
    "tracks": ["inbound"],
    "mediaFormat": {
      "encoding": "audio/x-mulaw",
      "sampleRate": 8000,
      "channels": 1
    },
    "customParameters": {
      "agent": "support"
    }
  }
}
```

## Audio from Vani

Audio arrives as base64-encoded 8 kHz µ-law frames in 20 ms chunks:

```json
{
  "event": "media",
  "sequenceNumber": "2",
  "streamSid": "MZ...",
  "media": {
    "track": "inbound",
    "chunk": "2",
    "timestamp": "20",
    "payload": "/////w=="
  }
}
```

The stream ends with:

```json
{
  "event": "stop",
  "streamSid": "MZ..."
}
```

## Audio back to the caller

For a `<Connect>` stream, send media events back on the same WebSocket:

```json
{
  "event": "media",
  "streamSid": "MZ...",
  "media": {
    "payload": "/////w=="
  }
}
```

The payload must be base64-encoded µ-law at 8 kHz. Use `clear` to drop queued outbound audio when you
want to interrupt a prompt:

```json
{
  "event": "clear",
  "streamSid": "MZ..."
}
```

`<Start>` streams are send-only; incoming `media` events are ignored.

## DTMF

For bidirectional streams, Vani accepts a `dtmf` event and forwards the digit to the Jio leg:

```json
{
  "event": "dtmf",
  "streamSid": "MZ...",
  "dtmf": {
    "digit": "5"
  }
}
```

## Minimal server

```js
import { WebSocketServer } from 'ws'

const wss = new WebSocketServer({ port: 8081 })

wss.on('connection', (ws) => {
  ws.on('message', (raw) => {
    const message = JSON.parse(raw.toString())
    if (message.event === 'start') {
      console.log('call', message.start.callSid)
    }
    if (message.event === 'media') {
      // message.media.payload is base64 µ-law
    }
  })
})
```

Expose the server over TLS (`wss://`) when Vani is not running on the same private network. The
stream URL is fetched by the media engine, so it must be reachable from the Vani host.
