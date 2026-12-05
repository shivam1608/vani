const fs = require('fs')
const http = require('http')
const path = require('path')
const { WebSocketServer } = require('ws')

const PORT = Number(process.env.PORT || 3000)
const HOST = process.env.HOST || '0.0.0.0'
const PUBLIC_WS_URL = (process.env.PUBLIC_WS_URL || '').trim()
const RECORD_DIR = process.env.RECORD_DIR || path.join(__dirname, 'recordings')
const ROBOT_FILE = path.join(__dirname, 'robot.ulaw')
const FRAME_BYTES = 160
const FRAME_MS = 20
const ROBOT_DELAY_MS = Number(process.env.ROBOT_DELAY_MS || 1000)

const robotAudio = fs.readFileSync(ROBOT_FILE)
fs.mkdirSync(RECORD_DIR, { recursive: true })

function escapeXml(value) {
  return value
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&apos;')
}

function wsURLFor(req) {
  if (PUBLIC_WS_URL) return PUBLIC_WS_URL
  return `ws://${req.headers.host || `127.0.0.1:${PORT}`}/stream`
}

function twiml(req) {
  return `<?xml version="1.0" encoding="UTF-8"?>
<Response>
  <Connect>
    <Stream url="${escapeXml(wsURLFor(req))}" />
  </Connect>
  <Record />
</Response>`
}

const server = http.createServer((req, res) => {
  const url = new URL(req.url || '/', `http://${req.headers.host || 'localhost'}`)

  if (url.pathname === '/health') {
    res.writeHead(200, { 'Content-Type': 'application/json' })
    res.end(JSON.stringify({ ok: true, ws: wsURLFor(req) }))
    return
  }

  if (url.pathname === '/twiml' && (req.method === 'GET' || req.method === 'POST')) {
    // Consume the form body Vani posts.
    req.resume()
    res.writeHead(200, { 'Content-Type': 'application/xml; charset=utf-8' })
    res.end(twiml(req))
    return
  }

  res.writeHead(404, { 'Content-Type': 'text/plain' })
  res.end('not found')
})

const wss = new WebSocketServer({ server, path: '/stream' })
console.log(`[wss-robot] HTTP ${HOST}:${PORT}`)
console.log(`[wss-robot] TwiML: http://127.0.0.1:${PORT}/twiml`)
console.log(`[wss-robot] WebSocket: ${PUBLIC_WS_URL || `ws://<host>:${PORT}/stream`}`)
console.log(`[wss-robot] Recordings: ${RECORD_DIR}`)

const MULAW_TABLE = new Int16Array(256)
for (let i = 0; i < 256; i += 1) {
  const u = ~i & 0xff
  let t = ((u & 0x0f) << 3) + 0x84
  t <<= (u & 0x70) >> 4
  MULAW_TABLE[i] = u & 0x80 ? 0x84 - t : t - 0x84
}

function createRecorder(callID) {
  const safeID = String(callID || Date.now()).replace(/[^a-zA-Z0-9_-]/g, '_')
  const filePath = path.join(RECORD_DIR, `${safeID}.wav`)
  const fd = fs.openSync(filePath, 'w')
  const header = Buffer.alloc(44)
  header.write('RIFF', 0)
  header.writeUInt32LE(0, 4)
  header.write('WAVE', 8)
  header.write('fmt ', 12)
  header.writeUInt32LE(16, 16)
  header.writeUInt16LE(1, 20)
  header.writeUInt16LE(1, 22)
  header.writeUInt32LE(8000, 24)
  header.writeUInt32LE(16000, 28)
  header.writeUInt16LE(2, 32)
  header.writeUInt16LE(16, 34)
  header.write('data', 36)
  header.writeUInt32LE(0, 40)
  fs.writeSync(fd, header)

  let dataBytes = 0
  let closed = false
  return {
    path: filePath,
    writeMuLaw(buf) {
      if (closed || buf.length === 0) return
      const pcm = Buffer.alloc(buf.length * 2)
      for (let i = 0; i < buf.length; i += 1) {
        pcm.writeInt16LE(MULAW_TABLE[buf[i]], i * 2)
      }
      fs.writeSync(fd, pcm)
      dataBytes += pcm.length
    },
    close() {
      if (closed) return
      closed = true
      const size = Buffer.alloc(4)
      size.writeUInt32LE(36 + dataBytes, 0)
      fs.writeSync(fd, size, 0, 4, 4)
      size.writeUInt32LE(dataBytes, 0)
      fs.writeSync(fd, size, 0, 4, 40)
      fs.closeSync(fd)
      console.log(`[wss-robot] saved ${this.path}`)
    },
  }
}

function startRobot(ws, streamSid) {
  let offset = 0
  let timer = null
  const send = () => {
    if (ws.readyState !== ws.OPEN) return
    if (offset >= robotAudio.length) {
      console.log('[wss-robot] robot prompt finished')
      return
    }
    let chunk = robotAudio.subarray(offset, offset + FRAME_BYTES)
    offset += chunk.length
    if (chunk.length < FRAME_BYTES) {
      chunk = Buffer.concat([chunk, Buffer.alloc(FRAME_BYTES - chunk.length, 0xff)])
    }
    ws.send(
      JSON.stringify({
        event: 'media',
        streamSid,
        media: { payload: chunk.toString('base64') },
      }),
    )
    timer = setTimeout(send, FRAME_MS)
  }
  timer = setTimeout(send, ROBOT_DELAY_MS)
  return () => {
    if (timer) clearTimeout(timer)
  }
}

wss.on('connection', (ws) => {
  let streamSid = ''
  let recorder = null
  let stopRobot = null
  let closed = false

  const finish = () => {
    if (closed) return
    closed = true
    if (stopRobot) stopRobot()
    if (recorder) recorder.close()
    recorder = null
  }

  ws.on('message', (raw) => {
    let message
    try {
      message = JSON.parse(raw.toString())
    } catch {
      return
    }

    if (message.event === 'start') {
      const start = message.start || {}
      streamSid = message.streamSid || start.streamSid || ''
      const callSid = start.callSid || streamSid
      console.log(`[wss-robot] call started sid=${callSid}`)
      recorder = createRecorder(callSid)
      stopRobot = startRobot(ws, streamSid)
      return
    }

    if (message.event === 'media' && recorder) {
      const payload = message.media && message.media.payload
      if (!payload) return
      try {
        recorder.writeMuLaw(Buffer.from(payload, 'base64'))
      } catch (err) {
        console.error('[wss-robot] recording write failed', err)
      }
      return
    }

    if (message.event === 'stop') {
      finish()
    }
  })

  ws.on('close', finish)
  ws.on('error', (err) => {
    console.error('[wss-robot] websocket error', err.message)
    finish()
  })
})

server.listen(PORT, HOST)
