//go:build !windows

package server

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"
)

// Unix 侧用域套接字实现（实施规格 §1 D7：`$XDG_RUNTIME_DIR/seelex-hub.sock`）。
//
// 与 Windows 的命名管道语义对齐：一个 Accept 一个连接、字节流、Close 之后
// Accept 返回 ErrListenerClosed。单实例由 boot 的锁保证，所以这里可以放心
// 删掉同名残留套接字文件（残留只可能来自被强杀的上一实例）。
type unixListener struct {
	listener net.Listener
}

func listenPipe(path string) (Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("hub/server: listen %q: %w", path, err)
	}
	_ = os.Remove(path)
	inner, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("hub/server: listen %q: %w", path, err)
	}
	// 0600：同机其它用户可以看见管道名，但不该能连进来。
	if err := os.Chmod(path, 0o600); err != nil {
		_ = inner.Close()
		return nil, fmt.Errorf("hub/server: chmod %q: %w", path, err)
	}
	return &unixListener{listener: inner}, nil
}

func (l *unixListener) Addr() string { return l.listener.Addr().String() }

func (l *unixListener) Accept() (io.ReadWriteCloser, error) {
	conn, err := l.listener.Accept()
	if err != nil {
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			return nil, err
		}
		return nil, ErrListenerClosed
	}
	return conn, nil
}

func (l *unixListener) Close() error {
	if err := l.listener.Close(); err != nil {
		return fmt.Errorf("hub/server: close listener: %w", err)
	}
	return nil
}

func dialPipe(ctx context.Context, path string, timeout time.Duration) (io.ReadWriteCloser, error) {
	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, fmt.Errorf("hub/server: dial %q: %w", path, err)
	}
	return conn, nil
}

func defaultPipePath() string {
	if runtimeDir := os.Getenv("XDG_RUNTIME_DIR"); runtimeDir != "" {
		return filepath.Join(runtimeDir, "seelex-hub.sock")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("seelex-hub-%d.sock", os.Getuid()))
}
