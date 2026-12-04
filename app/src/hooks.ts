import { useCallback, useEffect, useRef, useState } from 'react'

export function usePolling<T>(load: () => Promise<T>, intervalMs = 5000) {
  const [data, setData] = useState<T | null>(null)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)
  const alive = useRef(true)

  const reload = useCallback(async () => {
    try {
      const next = await load()
      if (!alive.current) return
      setData(next)
      setError('')
    } catch (err: any) {
      if (!alive.current) return
      setError(err?.message || 'Could not load data')
    } finally {
      if (alive.current) setLoading(false)
    }
  }, [load])

  useEffect(() => {
    alive.current = true
    reload()
    const timer = window.setInterval(reload, intervalMs)
    return () => {
      alive.current = false
      window.clearInterval(timer)
    }
  }, [reload, intervalMs])

  return { data, error, loading, reload, setData }
}

export function useInterval(callback: () => void, delay: number | null) {
  const saved = useRef(callback)
  useEffect(() => {
    saved.current = callback
  }, [callback])
  useEffect(() => {
    if (delay === null) return
    const id = window.setInterval(() => saved.current(), delay)
    return () => window.clearInterval(id)
  }, [delay])
}
