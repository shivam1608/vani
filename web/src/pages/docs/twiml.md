---
layout: ../../layouts/Docs.astro
title: TwiML reference
description: Supported TwiML verbs for prompts, DTMF menus, recordings, redirects, and media streams.
---

Vani executes a practical subset of TwiML. Verbs run in document order; `<Redirect>` and a completed
`<Gather>` action hand control to the next document.

## Supported verbs

| Verb | What it does |
| --- | --- |
| `<Connect><Stream>` | Bidirectional media takeover over a WebSocket |
| `<Start><Stream>` | One-way audio to a WebSocket |
| `<Say>` | Local text-to-speech with Piper |
| `<Play>` | Play an 8 kHz WAV file |
| `<Pause>` | Wait for a number of seconds |
| `<Record>` | Record the caller side |
| `<Gather>` | Collect DTMF digits and submit them to an action URL |
| `<Redirect>` | Continue with another TwiML document |
| `<Hangup>` | End the call |
| `<Reject>` | Reject the call before answering |

Not implemented: `<Dial>`, `<Gather input="speech">`, and speech recognition.

## Say

```xml
<Response>
  <Say language="en-US" voice="woman" loop="1">
    Welcome to Vani.
  </Say>
</Response>
```

| Attribute | Description |
| --- | --- |
| `language` | BCP-47 language tag, for example `en-US` or `hi-IN`. |
| `voice` | `man` selects the bundled Ryan voice, `woman` selects Lessac. Provider-style names map to gender where possible. |
| `loop` | Number of times to repeat. Default `1`. |

TTS is local and uses Piper low English voices. Output is cached in `/data/tts-cache`, so repeated prompts cost no synthesis CPU. Only English models are bundled; other languages return an error until a model is added.

## Play and Pause

```xml
<Response>
  <Play loop="2">https://example.com/prompt.wav</Play>
  <Pause length="2"/>
</Response>
```

`<Play>` accepts WAV files with PCM16, A-law, or µ-law audio. Other sample rates are resampled to
8 kHz.

## Gather

```xml
<Response>
  <Gather action="https://your-app.example/menu" numDigits="1" timeout="8">
    <Say voice="woman">Press 1 for sales. Press 2 for support.</Say>
  </Gather>
  <Say>No input received. Goodbye.</Say>
  <Hangup/>
</Response>
```

| Attribute | Default | Description |
| --- | --- | --- |
| `action` | current document URL | Where to POST or GET the result. |
| `method` | `POST` | `GET` or `POST`. |
| `input` | `dtmf` | DTMF only. `speech` is not implemented. |
| `numDigits` | unlimited | Finish as soon as this many digits are collected. |
| `finishOnKey` | `#` | Submit when this key is pressed. Set to `""` to disable. |
| `timeout` | `5` | Seconds to wait after the prompt or the last digit. |
| `actionOnEmptyResult` | `false` | Send the action request even when no digits were entered. |

Nested `<Say>`, `<Play>`, and `<Pause>` prompts are supported. Digits pressed while the prompt is
playing are buffered; the prompt is not cut off early.

### Action request

When input is received, Vani requests the action URL and applies the returned TwiML. The request
includes the standard call parameters plus:

| Parameter | Description |
| --- | --- |
| `Digits` | The collected digits. |

If the caller enters nothing, the original document continues with the next verb unless
`actionOnEmptyResult="true"`.

Relative action URLs resolve against the TwiML document URL. Inline TwiML has no document URL, so use
an absolute action URL when passing `Twiml` directly to the API.

## Redirect

```xml
<Response>
  <Say>One moment.</Say>
  <Redirect method="POST">https://your-app.example/next</Redirect>
</Response>
```

`<Redirect>` fetches the new document and continues there. Verbs after it are not executed. Redirect
loops are capped.

## Record

```xml
<Response>
  <Record maxLength="120" finishOnKey="#" playBeep="true"/>
</Response>
```

Recordings are caller-side WAV files stored in the `vani-data` volume. List them through the
[recordings endpoint](../api/#recordings).

## Media streams

```xml
<Response>
  <Connect>
    <Stream url="wss://your-app.example/audio">
      <Parameter name="agent" value="support"/>
    </Stream>
  </Connect>
</Response>
```

`<Connect>` takes over the call audio in both directions. `<Start>` sends audio to the WebSocket
without returning audio to the caller. See [Media Streams](../media-streams/).

## Hangup and Reject

```xml
<Response>
  <Say>Goodbye.</Say>
  <Hangup/>
</Response>
```

`<Reject>` is only useful before the call is answered. It rejects with `486 Busy Here`, or `603
Decline` when `reason="rejected"`.
