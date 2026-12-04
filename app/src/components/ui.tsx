import {
  Activity,
  Check,
  CheckCircle2,
  ChevronRight,
  CircleAlert,
  Clock3,
  Copy,
  Info,
  Loader2,
  Server,
  ShieldCheck,
  TriangleAlert,
  X,
} from 'lucide-react'
import {
  useEffect,
  useId,
  useRef,
  useState,
  type ButtonHTMLAttributes,
  type ReactNode,
} from 'react'
import { copyText } from '../api'

export function cx(...values: Array<string | false | null | undefined>) {
  return values.filter(Boolean).join(' ')
}

export function Spinner({ size = 16 }: { size?: number }) {
  return <Loader2 className="spin" size={size} aria-hidden="true" />
}

type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: 'primary' | 'secondary' | 'ghost' | 'danger' | 'quiet'
  size?: 'sm' | 'md'
  loading?: boolean
}

export function Button({
  variant = 'secondary',
  size = 'md',
  loading = false,
  className,
  children,
  disabled,
  ...rest
}: ButtonProps) {
  return (
    <button
      className={cx('btn', `btn--${variant}`, `btn--${size}`, className)}
      disabled={disabled || loading}
      {...rest}
    >
      {loading ? <Spinner size={15} /> : null}
      {children}
    </button>
  )
}

export function IconButton({
  label,
  className,
  children,
  ...rest
}: ButtonHTMLAttributes<HTMLButtonElement> & { label: string }) {
  return (
    <button
      type="button"
      className={cx('icon-btn', className)}
      aria-label={label}
      title={label}
      {...rest}
    >
      {children}
    </button>
  )
}

export function PageHeader({
  title,
  description,
  actions,
}: {
  title: string
  description?: string
  actions?: ReactNode
}) {
  return (
    <header className="page-head">
      <div>
        <h1>{title}</h1>
        {description ? <p>{description}</p> : null}
      </div>
      {actions ? <div className="page-actions">{actions}</div> : null}
    </header>
  )
}

export type Tone = 'success' | 'warning' | 'danger' | 'neutral' | 'info'

export function Pill({
  tone = 'neutral',
  children,
  dot = false,
}: {
  tone?: Tone
  children: ReactNode
  dot?: boolean
}) {
  return (
    <span className={cx('pill', `pill--${tone}`)}>
      {dot ? <span className="pill-dot" /> : null}
      {children}
    </span>
  )
}

export function registrationMeta(registration?: string, online = true) {
  if (!online) return { tone: 'danger' as Tone, label: 'Daemon offline' }
  switch (registration) {
    case 'registered':
      return { tone: 'success' as Tone, label: 'Registered' }
    case 'starting':
      return { tone: 'warning' as Tone, label: 'Starting' }
    case 'auth_required':
      return { tone: 'danger' as Tone, label: 'Reauthentication required' }
    case 'needs_config':
      return { tone: 'danger' as Tone, label: 'Needs setup' }
    case 'upstream_unavailable':
      return { tone: 'warning' as Tone, label: 'Router unreachable' }
    case 'stopped':
      return { tone: 'neutral' as Tone, label: 'Stopped' }
    default:
      return { tone: 'neutral' as Tone, label: registration || 'Unknown' }
  }
}

export function callTone(status: string): Tone {
  switch (status) {
    case 'completed':
      return 'success'
    case 'in-progress':
      return 'info'
    case 'ringing':
    case 'initiated':
    case 'queued':
      return 'warning'
    case 'failed':
    case 'busy':
    case 'no-answer':
    case 'canceled':
      return 'danger'
    default:
      return 'neutral'
  }
}

export function Notice({
  tone = 'info',
  title,
  children,
  action,
}: {
  tone?: Tone
  title?: string
  children: ReactNode
  action?: ReactNode
}) {
  const Icon =
    tone === 'danger' || tone === 'warning'
      ? TriangleAlert
      : tone === 'success'
        ? CheckCircle2
        : Info
  return (
    <div className={cx('notice', `notice--${tone}`)} role={tone === 'danger' ? 'alert' : 'status'}>
      <Icon size={17} aria-hidden="true" />
      <div className="notice-copy">
        {title ? <strong>{title}</strong> : null}
        <div>{children}</div>
      </div>
      {action ? <div className="notice-action">{action}</div> : null}
    </div>
  )
}

export function EmptyState({
  icon,
  title,
  description,
  action,
}: {
  icon: ReactNode
  title: string
  description: string
  action?: ReactNode
}) {
  return (
    <div className="empty-state">
      <div className="empty-icon" aria-hidden="true">
        {icon}
      </div>
      <h3>{title}</h3>
      <p>{description}</p>
      {action ? <div className="empty-action">{action}</div> : null}
    </div>
  )
}

type CopyState = 'idle' | 'copied' | 'failed'

export function CopyButton({
  value,
  label = 'Copy',
  className,
}: {
  value: string
  label?: string
  className?: string
}) {
  const [state, setState] = useState<CopyState>('idle')
  const timeout = useRef<number | undefined>(undefined)

  const copy = async () => {
    window.clearTimeout(timeout.current)
    try {
      await copyText(value)
      setState('copied')
    } catch {
      setState('failed')
    }
    timeout.current = window.setTimeout(() => setState('idle'), 1800)
  }

  useEffect(() => () => window.clearTimeout(timeout.current), [])

  return (
    <button
      type="button"
      className={cx(
        'copy-btn',
        state === 'copied' && 'is-copied',
        state === 'failed' && 'is-failed',
        className,
      )}
      onClick={copy}
      aria-label={state === 'copied' ? 'Copied' : state === 'failed' ? 'Copy failed' : label}
    >
      {state === 'failed' ? (
        <CircleAlert size={14} />
      ) : state === 'copied' ? (
        <Check size={14} />
      ) : (
        <Copy size={14} />
      )}
      <span>{state === 'failed' ? 'Copy failed' : state === 'copied' ? 'Copied' : label}</span>
      <span className="sr-only" aria-live="polite">
        {state === 'copied' ? 'Copied to clipboard' : state === 'failed' ? 'Copy failed' : ''}
      </span>
    </button>
  )
}

export function CopyChip({
  value,
  label,
  blurred = false,
}: {
  value: string
  label?: string
  blurred?: boolean
}) {
  const [state, setState] = useState<CopyState>('idle')
  const timeout = useRef<number | undefined>(undefined)

  const copy = async () => {
    window.clearTimeout(timeout.current)
    try {
      await copyText(value)
      setState('copied')
    } catch {
      setState('failed')
    }
    timeout.current = window.setTimeout(() => setState('idle'), 1600)
  }

  useEffect(() => () => window.clearTimeout(timeout.current), [])

  return (
    <button
      type="button"
      className={cx(
        'address-chip',
        blurred && 'privacy-blur-text',
        state === 'copied' && 'is-copied',
        state === 'failed' && 'is-failed',
      )}
      onClick={copy}
      title={state === 'failed' ? 'Copy failed' : `Copy ${value}`}
    >
      <span>{label || value}</span>
      {state === 'failed' ? (
        <CircleAlert size={11} />
      ) : state === 'copied' ? (
        <Check size={11} />
      ) : (
        <Copy size={11} />
      )}
    </button>
  )
}

export function Field({
  label,
  hint,
  error,
  children,
  className,
}: {
  label: string
  hint?: ReactNode
  error?: string
  children: ReactNode
  className?: string
}) {
  return (
    <div className={cx('field', error && 'field--error', className)}>
      <label className="field-label-wrap">
        <span className="field-label">{label}</span>
        {children}
      </label>
      {error ? (
        <span className="field-error" role="alert">
          <CircleAlert size={13} /> {error}
        </span>
      ) : hint ? (
        <span className="field-hint">{hint}</span>
      ) : null}
    </div>
  )
}

export function Switch({
  checked,
  onChange,
  disabled,
  label,
}: {
  checked: boolean
  onChange: (value: boolean) => void
  disabled?: boolean
  label: string
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      className={cx('switch', checked && 'is-on')}
      onClick={() => onChange(!checked)}
      disabled={disabled}
    >
      <span className="switch-thumb" />
    </button>
  )
}

export function Modal({
  open,
  onClose,
  title,
  description,
  children,
  footer,
  size = 'md',
  className,
}: {
  open: boolean
  onClose: () => void
  title: string
  description?: string
  children: ReactNode
  footer?: ReactNode
  size?: 'sm' | 'md' | 'lg' | 'sheet'
  className?: string
}) {
  const ref = useRef<HTMLDialogElement>(null)
  const titleId = useId()

  useEffect(() => {
    const dialog = ref.current
    if (!dialog) return
    if (open && !dialog.open) dialog.showModal()
    if (!open && dialog.open) dialog.close()
  }, [open])

  useEffect(() => {
    const dialog = ref.current
    if (!dialog) return
    const cancel = (event: Event) => {
      event.preventDefault()
      onClose()
    }
    dialog.addEventListener('cancel', cancel)
    return () => dialog.removeEventListener('cancel', cancel)
  }, [onClose])

  return (
    <dialog
      ref={ref}
      className={cx('modal', `modal--${size}`, className)}
      aria-labelledby={titleId}
      onClick={(event) => {
        if (event.target === event.currentTarget) onClose()
      }}
    >
      <div className="modal-inner">
        <header className="modal-head">
          <div>
            <h2 id={titleId}>{title}</h2>
            {description ? <p>{description}</p> : null}
          </div>
          <IconButton label="Close dialog" onClick={onClose}>
            <X size={16} />
          </IconButton>
        </header>
        <div className="modal-body">{children}</div>
        {footer ? <footer className="modal-foot">{footer}</footer> : null}
      </div>
    </dialog>
  )
}

export function ConfirmDialog({
  open,
  onClose,
  onConfirm,
  title,
  description,
  confirmLabel = 'Confirm',
  cancelLabel = 'Cancel',
  tone = 'danger',
  requireText,
  busy = false,
}: {
  open: boolean
  onClose: () => void
  onConfirm: () => void
  title: string
  description: ReactNode
  confirmLabel?: string
  cancelLabel?: string
  tone?: 'danger' | 'primary'
  requireText?: string
  busy?: boolean
}) {
  const [text, setText] = useState('')

  useEffect(() => {
    if (!open) setText('')
  }, [open])

  const ready = !requireText || text === requireText
  return (
    <Modal
      open={open}
      onClose={onClose}
      title={title}
      size="sm"
      footer={
        <>
          <Button variant="secondary" onClick={onClose} disabled={busy}>
            {cancelLabel}
          </Button>
          <Button
            variant={tone === 'danger' ? 'danger' : 'primary'}
            onClick={onConfirm}
            disabled={!ready}
            loading={busy}
          >
            {confirmLabel}
          </Button>
        </>
      }
    >
      <div className="stack-16">
        <p className="text-secondary">{description}</p>
        {requireText ? (
          <Field label={`Type ${requireText} to confirm`}>
            <input
              value={text}
              onChange={(event) => setText(event.target.value)}
              autoComplete="off"
              spellCheck={false}
            />
          </Field>
        ) : null}
      </div>
    </Modal>
  )
}

export function SectionHeader({
  title,
  description,
  action,
}: {
  title: string
  description?: string
  action?: ReactNode
}) {
  return (
    <div className="section-head">
      <div>
        <h2>{title}</h2>
        {description ? <p>{description}</p> : null}
      </div>
      {action ? <div className="section-action">{action}</div> : null}
    </div>
  )
}

export function MetaRow({
  icon,
  label,
  value,
  tone,
}: {
  icon?: ReactNode
  label: string
  value: ReactNode
  tone?: 'success' | 'warning' | 'danger' | 'neutral' | 'info'
}) {
  return (
    <div className="meta-row">
      <span className="meta-label">
        {icon ? <span className="meta-icon">{icon}</span> : null}
        {label}
      </span>
      <span className={cx('meta-value', tone && `meta-value--${tone}`)}>{value}</span>
    </div>
  )
}

export function HealthIcon({ ok, pending = false }: { ok: boolean; pending?: boolean }) {
  if (ok) return <CheckCircle2 size={15} className="text-success" aria-label="Healthy" />
  if (pending) return <Clock3 size={15} className="text-warning" aria-label="Pending" />
  return <CircleAlert size={15} className="text-danger" aria-label="Unhealthy" />
}

export function QuickLink({
  icon,
  label,
  description,
  onClick,
}: {
  icon: ReactNode
  label: string
  description: string
  onClick: () => void
}) {
  return (
    <button type="button" className="quick-link" onClick={onClick}>
      <span className="quick-icon">{icon}</span>
      <span className="quick-copy">
        <strong>{label}</strong>
        <span>{description}</span>
      </span>
      <ChevronRight size={16} className="muted" />
    </button>
  )
}

export const StatusIcons = {
  activity: Activity,
  server: Server,
  clock: Clock3,
  shield: ShieldCheck,
}
