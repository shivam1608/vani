export type Theme = 'light' | 'dark'

const STORAGE_KEY = 'vani:theme'
const listeners = new Set<() => void>()
let current: Theme | null = null

export function getStoredTheme(): Theme {
  try {
    const saved = window.localStorage.getItem(STORAGE_KEY)
    if (saved === 'light' || saved === 'dark') return saved
  } catch {
    /* localStorage can be unavailable in private contexts */
  }
  return window.matchMedia?.('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
}

export function getTheme(): Theme {
  if (current === null) current = getStoredTheme()
  return current
}

export function setTheme(theme: Theme) {
  current = theme
  document.documentElement.dataset.theme = theme
  document.documentElement.style.colorScheme = theme
  document
    .querySelector('meta[name="theme-color"]')
    ?.setAttribute('content', theme === 'dark' ? '#1f1e1e' : '#f6f7f9')
  try {
    window.localStorage.setItem(STORAGE_KEY, theme)
  } catch {
    /* ignore storage failures */
  }
  listeners.forEach((listener) => listener())
}

export function initTheme() {
  setTheme(getStoredTheme())
}

export function subscribeTheme(listener: () => void) {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}
