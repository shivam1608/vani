export function withBase(path = '/') {
  const base = (import.meta.env.BASE_URL || '/').replace(/\/+$/, '')
  const clean = path.startsWith('/') ? path : `/${path}`
  if (clean === '/') return base ? `${base}/` : '/'
  return `${base}${clean}`
}
