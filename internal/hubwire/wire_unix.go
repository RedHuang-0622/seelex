//go:build !windows

package hubwire

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"
)

func dialPipe(ctx context.Context, path string, timeout time.Duration) (io.ReadWriteCloser, error) {
	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, fmt.Errorf("hubwire: dial %q: %w", path, err)
	}
	return conn, nil
}

func splitDuplex(conn io.ReadWriteCloser) (io.Reader, io.Writer, io.Closer, error) {
	return conn, conn, nil, nil
}

func defaultPipePath() string {
	if runtimeDir := os.Getenv("XDG_RUNTIME_DIR"); runtimeDir != "" {
		return filepath.Join(runtimeDir, "seelex-hub.sock")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("seelex-hub-%d.sock", os.Getuid()))
}

func pipeHandleOf(io.ReadWriteCloser) uintptr {
	return 0
}

func closeConnection(conn io.Closer, _ uintptr, _ func(format string, args ...any)) {
	if conn != nil {
		_ = conn.Close()
	}
}
