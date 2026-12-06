import type { APIRoute } from 'astro'

const basePath = (import.meta.env.BASE_URL || '/').replace(/\/+$/, '')

export const GET: APIRoute = ({ site }) => {
  const origin = site ?? new URL('https://vani.shivzee.in')
  const sitemap = new URL(`${basePath}/sitemap-index.xml`, origin)
  const body = `User-agent: *\nAllow: /\n\nSitemap: ${sitemap}\n`
  return new Response(body, {
    headers: {
      'Content-Type': 'text/plain; charset=utf-8',
    },
  })
}
