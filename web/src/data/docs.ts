export type DocsNavItem = {
  label: string
  href: string
}

export type DocsNavGroup = {
  title: string
  items: DocsNavItem[]
}

export const docsNav: DocsNavGroup[] = [
  {
    title: 'Start here',
    items: [
      { label: 'Quick start', href: '/docs/' },
      { label: 'REST API', href: '/docs/api/' },
      { label: 'Call routing', href: '/docs/routing/' },
      { label: 'MCP', href: '/docs/mcp/' },
    ],
  },
  {
    title: 'TwiML & media',
    items: [
      { label: 'TwiML reference', href: '/docs/twiml/' },
      { label: 'Media Streams', href: '/docs/media-streams/' },
      { label: 'Webhooks', href: '/docs/webhooks/' },
    ],
  },
  {
    title: 'Reference',
    items: [{ label: 'Errors & limits', href: '/docs/errors/' }],
  },
]

export const flatDocsNav = docsNav.flatMap((group) => group.items)

export function normalizePath(path: string) {
  return path.endsWith('/') ? path : `${path}/`
}
