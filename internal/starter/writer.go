package starter

import (
	"bytes"
	"io"
	"sync"
)

// switchWriter captures a child's stderr until the Host is ready, then passes
// it through to the Starter's stderr. It bounds startup capture to avoid
// unbounded memory growth if a child misbehaves.
type switchWriter struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
	dst   io.Writer
	trunc bool
}

func newSwitchWriter(limit int) *switchWriter {
	return &switchWriter{limit: limit}
}

func (w *switchWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.dst != nil {
		return w.dst.Write(p)
	}
	remaining := w.limit - w.buf.Len()
	if remaining > 0 {
		if len(p) <= remaining {
			_, _ = w.buf.Write(p)
		} else {
			_, _ = w.buf.Write(p[:remaining])
			w.trunc = true
		}
	} else if len(p) > 0 {
		w.trunc = true
	}
	return len(p), nil
}

func (w *switchWriter) PassTo(dst io.Writer) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.dst != nil {
		return
	}
	w.dst = dst
	if dst != nil && w.buf.Len() > 0 {
		// Startup stderr (including the Host banner) was captured only to keep
		// it quiet on failures. Once the Host is confirmed ready, forward it so
		// the interactive console sees the banner and startup notes.
		_, _ = dst.Write(w.buf.Bytes())
	}
}

func (w *switchWriter) Captured() []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]byte(nil), w.buf.Bytes()...)
}
