package llm

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"time"
)

// sseIdleTimeout bounds how long an SSE stream may stay silent between events
// before the watchdog gives up and closes the body. A stalled connection would
// otherwise block in ReadString forever: http.Client.Timeout must stay unset
// (it would clip legitimate long streams), so per-read liveness is enforced
// here instead.
const sseIdleTimeout = 60 * time.Second

// idleWatchdogReader wraps a response body and closes it once no bytes have
// arrived for the idle timeout, unblocking the pending Read.
type idleWatchdogReader struct {
	r        io.Reader
	timeout  time.Duration
	closeFn  func() error
	timer    *time.Timer
	timedOut atomic.Bool
}

func newIdleWatchdogReader(body io.ReadCloser, timeout time.Duration) *idleWatchdogReader {
	w := &idleWatchdogReader{r: body, timeout: timeout, closeFn: body.Close}
	w.armTimer()
	return w
}

func (w *idleWatchdogReader) armTimer() {
	if w.timer != nil {
		w.timer.Stop()
	}
	w.timer = time.AfterFunc(w.timeout, func() {
		w.timedOut.Store(true)
		// Concurrent Close is safe for http response bodies; it makes the
		// pending Read below return instead of blocking on a dead peer.
		w.closeFn()
	})
}

func (w *idleWatchdogReader) Read(p []byte) (int, error) {
	n, err := w.r.Read(p)
	if n > 0 {
		w.armTimer() // fresh bytes: push the idle deadline out
	}
	if err != nil && w.timedOut.Load() {
		err = fmt.Errorf("llm: sse stream idle for %v: %w", w.timeout, err)
	}
	return n, err
}

func (w *idleWatchdogReader) Close() error {
	if w.timer != nil {
		w.timer.Stop()
	}
	return w.closeFn()
}

// sseScanner reads Server-Sent Events from a response body, yielding the
// (event, data) pair of each message. Anthropic uses named events; OpenAI uses
// bare data lines. Both are handled.
type sseScanner struct {
	r *bufio.Reader
}

func newSSEScanner(body io.Reader) *sseScanner {
	return &sseScanner{r: bufio.NewReaderSize(body, 64*1024)}
}

// next returns the next event's (type, data). event is "" for bare-data streams.
// Returns io.EOF at end of stream.
func (s *sseScanner) next() (event, data string, err error) {
	var buf bytes.Buffer
	for {
		line, rerr := s.r.ReadString('\n')
		if rerr != nil {
			if rerr == io.EOF && (buf.Len() > 0 || event != "") {
				return event, strings.TrimRight(buf.String(), "\n"), nil
			}
			return "", "", rerr
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			if buf.Len() > 0 || event != "" {
				return event, strings.TrimRight(buf.String(), "\n"), nil
			}
			continue
		}
		switch {
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(line[len("event:"):])
		case strings.HasPrefix(line, "data:"):
			d := line[len("data:"):]
			d = strings.TrimPrefix(d, " ")
			buf.WriteString(d)
			buf.WriteByte('\n')
		default:
			// comment / unknown field — ignore
		}
	}
}
