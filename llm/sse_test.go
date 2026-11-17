package llm

import (
	"io"
	"strings"
	"testing"
	"time"
)

// TestIdleWatchdogReaderTimesOut verifies that a stream which goes silent is
// closed after the idle timeout, unblocking the pending Read with an error
// that identifies the stall.
func TestIdleWatchdogReaderTimesOut(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	rc := newIdleWatchdogReader(pr, 50*time.Millisecond)
	defer rc.Close()

	errCh := make(chan error, 1)
	go func() {
		_, err := io.ReadAll(rc)
		errCh <- err
	}()

	select {
	case err := <-errCh:
		if err == nil || !strings.Contains(err.Error(), "idle") {
			t.Fatalf("expected idle-timeout error, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Read blocked past the idle timeout — watchdog did not fire")
	}
}

// TestIdleWatchdogReaderResetsOnData verifies the deadline is pushed out on
// every read: a slow but live stream (gaps shorter than the timeout) must
// survive well past a single timeout window.
func TestIdleWatchdogReaderResetsOnData(t *testing.T) {
	pr, pw := io.Pipe()
	rc := newIdleWatchdogReader(pr, 80*time.Millisecond)
	defer rc.Close()

	go func() {
		// 6 chunks at 40ms spacing = 240ms total, 3x the idle timeout.
		for i := 0; i < 6; i++ {
			if _, err := pw.Write([]byte("chunk\n")); err != nil {
				return
			}
			time.Sleep(40 * time.Millisecond)
		}
		pw.Close()
	}()

	start := time.Now()
	n, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("live stream was cut: %v", err)
	}
	if got := len(n); got != 6*len("chunk\n") {
		t.Fatalf("read %d bytes, want %d", got, 6*len("chunk\n"))
	}
	if elapsed := time.Since(start); elapsed < 200*time.Millisecond {
		t.Fatalf("stream ended suspiciously early (%v) — chunks were dropped", elapsed)
	}
}
