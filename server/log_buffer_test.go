//revive:disable:confusing-naming
package server_test

import (
	"bytes"
	"sync"
)

// syncLogBuffer is a concurrency-safe sink for the lumber logger. Job workers
// log from goroutines the test goroutine does not join before reading, so a
// bare bytes.Buffer both races and corrupts its slice (the observed panic was
// "slice bounds out of range" inside bytes.Buffer.grow).
//
// site_error_handling_test.go declares the same adapter in package server, and
// the external test package cannot reach that unexported declaration, so the
// duplicate is unavoidable; Write/Close/String are fixed by io.WriteCloser.
// Revive's confusing-naming compares identifiers across every file in the
// directory, so this file disables it too (see the file-level disable above).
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
