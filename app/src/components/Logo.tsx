export default function Logo({
  variant = 'dark',
  compact = false,
}: {
  variant?: 'dark' | 'light'
  compact?: boolean
}) {
  const light = variant === 'light'
  return (
    <span className={`logo${light ? ' logo--light' : ''}`} aria-label="Vani">
      <svg
        className="logo-mark"
        width="30"
        height="30"
        viewBox="0 0 32 32"
        role="img"
        aria-hidden="true"
      >
        <rect
          width="32"
          height="32"
          rx="8.5"
          fill={light ? 'rgba(255,255,255,0.12)' : '#0B1F3A'}
          stroke={light ? 'rgba(255,255,255,0.18)' : 'none'}
        />
        <g fill={light ? '#FFFFFF' : '#FFFFFF'}>
          <rect x="6.5" y="12.5" width="3" height="7" rx="1.5" opacity="0.72" />
          <rect x="11.5" y="9.5" width="3" height="13" rx="1.5" opacity="0.9" />
          <rect x="16.5" y="6.5" width="3" height="19" rx="1.5" />
          <rect x="21.5" y="10.5" width="3" height="11" rx="1.5" opacity="0.82" />
        </g>
      </svg>
      {!compact && <span className="logo-word">vani</span>}
    </span>
  )
}
