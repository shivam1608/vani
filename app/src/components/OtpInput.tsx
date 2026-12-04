import { useEffect, useRef } from 'react'

export default function OtpInput({
  value,
  onChange,
  length = 6,
  disabled = false,
  invalid = false,
  autoFocus = false,
  onComplete,
}: {
  value: string
  onChange: (value: string) => void
  length?: number
  disabled?: boolean
  invalid?: boolean
  autoFocus?: boolean
  onComplete?: (value: string) => void
}) {
  const refs = useRef<Array<HTMLInputElement | null>>([])
  const completed = useRef('')

  useEffect(() => {
    if (autoFocus) refs.current[0]?.focus()
  }, [autoFocus])

  useEffect(() => {
    if (value.length === length) {
      if (completed.current !== value) {
        completed.current = value
        onComplete?.(value)
      }
    } else {
      completed.current = ''
    }
  }, [value, length, onComplete])

  const focusAt = (index: number) => {
    const input = refs.current[Math.max(0, Math.min(index, length - 1))]
    input?.focus()
    input?.select()
  }

  const setValue = (next: string) => {
    onChange(next.slice(0, length))
  }

  const handleChange = (index: number, raw: string) => {
    const digits = raw.replace(/\D/g, '')
    if (!digits) {
      const chars = value.split('')
      chars[index] = ''
      setValue(chars.join(''))
      return
    }
    const chars = value.padEnd(length, ' ').split('')
    for (let i = 0; i < digits.length && index + i < length; i += 1) {
      chars[index + i] = digits[i]
    }
    const next = chars.join('').replace(/ /g, '').slice(0, length)
    setValue(next)
    focusAt(index + digits.length)
  }

  const handleKeyDown = (index: number, event: React.KeyboardEvent<HTMLInputElement>) => {
    if (event.key === 'Backspace') {
      event.preventDefault()
      const chars = value.split('')
      if (chars[index]) {
        chars[index] = ''
        setValue(chars.join(''))
      } else if (index > 0) {
        chars[index - 1] = ''
        setValue(chars.join(''))
        focusAt(index - 1)
      }
    } else if (event.key === 'ArrowLeft') {
      event.preventDefault()
      focusAt(index - 1)
    } else if (event.key === 'ArrowRight') {
      event.preventDefault()
      focusAt(index + 1)
    } else if (event.key === 'Enter') {
      event.preventDefault()
      onComplete?.(value)
    }
  }

  const handlePaste = (event: React.ClipboardEvent) => {
    event.preventDefault()
    const digits = event.clipboardData.getData('text').replace(/\D/g, '').slice(0, length)
    if (!digits) return
    setValue(digits)
    focusAt(digits.length - 1)
  }

  return (
    <div
      className={`otp${invalid ? ' otp--invalid' : ''}`}
      role="group"
      aria-label="One-time passcode"
      onPaste={handlePaste}
    >
      {Array.from({ length }).map((_, index) => (
        <input
          key={index}
          ref={(node) => {
            refs.current[index] = node
          }}
          value={value[index] || ''}
          onChange={(event) => handleChange(index, event.target.value)}
          onKeyDown={(event) => handleKeyDown(index, event)}
          onFocus={(event) => event.target.select()}
          inputMode="numeric"
          pattern="[0-9]*"
          maxLength={1}
          autoComplete={index === 0 ? 'one-time-code' : 'off'}
          aria-label={`Digit ${index + 1} of ${length}`}
          aria-invalid={invalid}
          disabled={disabled}
        />
      ))}
    </div>
  )
}
