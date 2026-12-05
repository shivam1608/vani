const http = require('http')

const PORT = Number(process.env.PORT || 3200)
const HOST = process.env.HOST || '0.0.0.0'
const PUBLIC_BASE_URL = (process.env.PUBLIC_BASE_URL || '').trim().replace(/\/$/, '')
const SALES_WS_URL = (process.env.SALES_WS_URL || '').trim()
const SUPPORT_WS_URL = (process.env.SUPPORT_WS_URL || '').trim()
const VOICE = process.env.VOICE || 'woman'
const MENU_TIMEOUT = Number(process.env.MENU_TIMEOUT || 15)
const RECORD = process.env.RECORD !== 'false'

function escapeXml(value) {
  return value
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&apos;')
}

function baseURL(req) {
  if (PUBLIC_BASE_URL) return PUBLIC_BASE_URL
  const proto = req.headers['x-forwarded-proto'] || 'http'
  return `${proto}://${req.headers.host || `127.0.0.1:${PORT}`}`
}

function menu(req) {
  return `<?xml version="1.0" encoding="UTF-8"?>
<Response>
  ${RECORD ? '<Record />' : ''}
  <Gather
      action="${escapeXml(baseURL(req))}/ivr/select"
      method="POST"
      numDigits="1"
      timeout="${MENU_TIMEOUT}"
      actionOnEmptyResult="true">
    <Say voice="${escapeXml(VOICE)}">Press 1 for sales. Press 2 for support. Press 0 to repeat this menu.</Say>
  </Gather>
  <Say voice="${escapeXml(VOICE)}">No input received. Goodbye.</Say>
  <Hangup />
</Response>`
}

function selection(req, digits) {
  if (digits === '1') {
    if (SALES_WS_URL) {
      return `<?xml version="1.0" encoding="UTF-8"?>
<Response>
  <Say voice="${escapeXml(VOICE)}">Connecting you to sales.</Say>
  <Connect>
    <Stream url="${escapeXml(SALES_WS_URL)}" />
  </Connect>
</Response>`
    }
    return `<?xml version="1.0" encoding="UTF-8"?>
<Response>
  <Say voice="${escapeXml(VOICE)}">Connecting you to sales. This demo has no sales stream configured. Goodbye.</Say>
  <Hangup />
</Response>`
  }

  if (digits === '2') {
    if (SUPPORT_WS_URL) {
      return `<?xml version="1.0" encoding="UTF-8"?>
<Response>
  <Say voice="${escapeXml(VOICE)}">Connecting you to support.</Say>
  <Connect>
    <Stream url="${escapeXml(SUPPORT_WS_URL)}" />
  </Connect>
</Response>`
    }
    return `<?xml version="1.0" encoding="UTF-8"?>
<Response>
  <Say voice="${escapeXml(VOICE)}">Connecting you to support. This demo has no support stream configured. Goodbye.</Say>
  <Hangup />
</Response>`
  }

  if (digits === '0') {
    return `<?xml version="1.0" encoding="UTF-8"?>
<Response>
  <Say voice="${escapeXml(VOICE)}">Returning to the main menu.</Say>
  <Redirect>${escapeXml(baseURL(req))}/ivr</Redirect>
</Response>`
  }

  if (!digits) {
    return `<?xml version="1.0" encoding="UTF-8"?>
<Response>
  <Say voice="${escapeXml(VOICE)}">No input received. Goodbye.</Say>
  <Hangup />
</Response>`
  }

  return `<?xml version="1.0" encoding="UTF-8"?>
<Response>
  <Say voice="${escapeXml(VOICE)}">That option is not valid.</Say>
  <Redirect>${escapeXml(baseURL(req))}/ivr</Redirect>
</Response>`
}

function readBody(req) {
  return new Promise((resolve) => {
    let body = ''
    req.on('data', (chunk) => {
      body += chunk
      if (body.length > 1024 * 1024) req.destroy()
    })
    req.on('end', () => resolve(body))
    req.on('error', () => resolve(''))
  })
}

const server = http.createServer(async (req, res) => {
  const url = new URL(req.url || '/', `http://${req.headers.host || 'localhost'}`)
  const method = req.method || 'GET'

  if (url.pathname === '/health') {
    res.writeHead(200, { 'Content-Type': 'application/json' })
    res.end(JSON.stringify({ ok: true, menu: `${baseURL(req)}/ivr` }))
    return
  }

  if (url.pathname === '/ivr' || url.pathname === '/twiml') {
    if (method === 'POST') await readBody(req)
    res.writeHead(200, { 'Content-Type': 'application/xml; charset=utf-8' })
    res.end(menu(req))
    return
  }

  if (url.pathname === '/ivr/select') {
    let digits = url.searchParams.get('Digits') || ''
    if (method === 'POST') {
      const body = await readBody(req)
      const params = new URLSearchParams(body)
      digits = params.get('Digits') || ''
    }
    res.writeHead(200, { 'Content-Type': 'application/xml; charset=utf-8' })
    res.end(selection(req, digits))
    return
  }

  res.writeHead(404, { 'Content-Type': 'text/plain' })
  res.end('not found')
})

server.listen(PORT, HOST)
console.log(`[twiml-ivr] HTTP ${HOST}:${PORT}`)
console.log(`[twiml-ivr] Menu: ${PUBLIC_BASE_URL || `http://127.0.0.1:${PORT}`}/ivr`)
console.log(`[twiml-ivr] Sales stream: ${SALES_WS_URL || '(not configured)'}`)
console.log(`[twiml-ivr] Support stream: ${SUPPORT_WS_URL || '(not configured)'}`)
console.log(`[twiml-ivr] Recording: ${RECORD ? 'enabled via <Record/>' : 'disabled'}`)
