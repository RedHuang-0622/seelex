// Package hubwire owns the platform IPC that connects a frontend or sessiond
// to the hub. It knows how to establish and split a duplex byte stream; it does
// not know the hub protocol or any application command.
package hubwire

import (
	"context"
	"io"
	"time"
)

// Dial connects to the local hub transport endpoint.
func Dial(ctx context.Context, path string, timeout time.Duration) (io.ReadWriteCloser, error) {
	return dialPipe(ctx, path, timeout)
}

// SplitDuplex separates the read and write sides of a duplex connection.
//
// Windows duplicates the file handle because internal/poll keeps mutable offset
// state on the poll.FD. Unix returns the original connection for both sides.
// The returned extra closer owns a duplicated handle when one was created.
func SplitDuplex(conn io.ReadWriteCloser) (io.Reader, io.Writer, io.Closer, error) {
	return splitDuplex(conn)
}

// DefaultPipePath returns the platform default hub endpoint.
func DefaultPipePath() string {
	return defaultPipePath()
}

// PipeHandleOf returns the native handle behind conn when it is available.
func PipeHandleOf(conn io.ReadWriteCloser) uintptr {
	return pipeHandleOf(conn)
}

// CloseConnection closes conn without waiting forever for a suspended read to
// return. Windows retries cancellation within a bounded budget; other platforms
// close synchronously.
func CloseConnection(conn io.Closer, handle uintptr, logf func(format string, args ...any)) {
	closeConnection(conn, handle, logf)
}
