package v1_test

import (
	"bytes"
	"sync"
)

// syncLogBuffer is a concurrency-safe sink for the lumber logger. Background
// job workers log from goroutines the test goroutine does not join before
// reading, so a bare bytes.Buffer both races and corrupts its slice (the
// observed panic was "slice bounds out of range" inside bytes.Buffer.grow).
type syncLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (*syncLogBuffer) Close() error { return nil }

func (b *syncLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
