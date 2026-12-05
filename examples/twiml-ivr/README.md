# TwiML IVR example

A self-contained IVR that uses only Vani's supported TwiML verbs.

- Press 1 → sales
- Press 2 → support
- Press 0 → repeat menu
- No input → goodbye
- Invalid digit → prompt and repeat
- `<Record />` records the caller side in Vani

The menu waits **15 seconds after the prompt finishes** for a digit. The timeout
starts after the prompt, not when the call is answered, so give callers a moment
before the goodbye message plays.

The sales/support options can connect to a WebSocket media stream, or simply
play a message and hang up if no stream is configured.

## Run

```bash
cd examples/twiml-ivr
npm start
```

By default it listens on `0.0.0.0:3200`.

Optional environment variables:

```bash
PORT=3200
PUBLIC_BASE_URL=http://192.168.29.25:3200
SALES_WS_URL=wss://your-app.example/sales
SUPPORT_WS_URL=wss://your-app.example/support
VOICE=woman
RECORD=true
MENU_TIMEOUT=15
```

`PUBLIC_BASE_URL` is used to build the `<Gather action>` and `<Redirect>` URLs.
Set it to the address Vani uses to reach this server. If omitted, the request
Host header is used.

## Configure Vani

In **Routing → Inbound**, set the fallback to **TwiML URL** and enter:

```text
http://192.168.29.25:3200/ivr
```

Or add an inbound rule with action **TwiML URL** and the same URL.

Vani posts the call parameters to the URL and executes the returned TwiML.
The IVR posts the selected digit to `/ivr/select`, which returns the next TwiML.

## Inline version

`ivr.twiml` contains the same menu for use as inline TwiML. Replace the
placeholder action URL with the address Vani can reach:

```xml
<Gather action="http://192.168.29.25:3200/ivr/select" ...>
```

Inline TwiML needs an absolute action URL; relative URLs only work when the
menu is fetched from this server.

## Recording

The menu starts with `<Record />`, so Vani records the caller side and shows the
recording on the Calls page. Set `RECORD=false` to disable it.

## Test with curl

```bash
curl -s http://127.0.0.1:3200/ivr
curl -s -X POST http://127.0.0.1:3200/ivr/select -d 'Digits=1'
curl -s -X POST http://127.0.0.1:3200/ivr/select -d 'Digits=0'
curl -s -X POST http://127.0.0.1:3200/ivr/select -d 'Digits=9'
```
