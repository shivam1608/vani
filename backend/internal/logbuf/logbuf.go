package logbuf

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

type Entry struct {
	Time    time.Time `json:"time"`
	Source  string    `json:"source"`
	Level   string    `json:"level"`
	Message string    `json:"message"`
}

type Buffer struct {
	mu      sync.Mutex
	max     int
	entries []Entry
	subs    map[chan Entry]struct{}
}

func New(max int) *Buffer {
	if max <= 0 {
		max = 500
	}
	return &Buffer{max: max, subs: make(map[chan Entry]struct{})}
}

func (b *Buffer) Add(source, level, message string) {
	if message == "" {
		return
	}
	entry := Entry{Time: time.Now(), Source: source, Level: level, Message: message}
	b.mu.Lock()
	b.entries = append(b.entries, entry)
	if len(b.entries) > b.max {
		b.entries = b.entries[len(b.entries)-b.max:]
	}
	for ch := range b.subs {
		select {
		case ch <- entry:
		default:
		}
	}
	b.mu.Unlock()
}

func (b *Buffer) Snapshot(n int) []Entry {
	b.mu.Lock()
	defer b.mu.Unlock()
	if n <= 0 || n > len(b.entries) {
		n = len(b.entries)
	}
	out := make([]Entry, n)
	copy(out, b.entries[len(b.entries)-n:])
	return out
}

func (b *Buffer) Subscribe() (<-chan Entry, func()) {
	ch := make(chan Entry, 128)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	cancel := func() {
		b.mu.Lock()
		if _, ok := b.subs[ch]; ok {
			delete(b.subs, ch)
			close(ch)
		}
		b.mu.Unlock()
	}
	return ch, cancel
}

// Writer adapts Buffer to the io.Writer that libraries like pjsua-style
// loggers expect (line-oriented).
type Writer struct {
	Buffer *Buffer
	Source string
}

func (w Writer) Write(p []byte) (int, error) {
	for _, line := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		w.Buffer.Add(w.Source, "info", line)
	}
	return len(p), nil
}

func (w Writer) Printf(format string, args ...any) {
	w.Buffer.Add(w.Source, "info", fmt.Sprintf(format, args...))
}
