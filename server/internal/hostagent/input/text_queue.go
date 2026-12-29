package input

import "sync"

// All routes inject text into the same system input queue. Keep whole text
// jobs ordered without making the control reader wait for the OS.
type TextQueue struct {
	mu      sync.Mutex
	pending []func()
	running bool
}

const maxPendingTextJobs = 16

func (q *TextQueue) Submit(inject func()) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) >= maxPendingTextJobs {
		return false
	}
	q.pending = append(q.pending, inject)
	if !q.running {
		q.running = true
		go q.drain()
	}
	return true
}

func (q *TextQueue) drain() {
	for {
		q.mu.Lock()
		if len(q.pending) == 0 {
			q.pending = nil
			q.running = false
			q.mu.Unlock()
			return
		}
		inject := q.pending[0]
		q.pending[0] = nil
		q.pending = q.pending[1:]
		q.mu.Unlock()
		inject()
	}
}

const MaxTextRunes = 4096

// SanitizeText normalizes CRLF to LF, removes NUL bytes, and caps length for safe keystroke injection.
func SanitizeText(text string) string {
	if text == "" {
		return ""
	}
	out := make([]rune, 0, min(len(text), MaxTextRunes))
	prevCR := false
	for _, r := range text {
		if r == 0 {
			continue
		}
		if r == '\r' {
			out = append(out, '\n')
			prevCR = true
			if len(out) >= MaxTextRunes {
				break
			}
			continue
		}
		if r == '\n' && prevCR {
			prevCR = false
			continue
		}
		prevCR = false
		out = append(out, r)
		if len(out) >= MaxTextRunes {
			break
		}
	}
	return string(out)
}
