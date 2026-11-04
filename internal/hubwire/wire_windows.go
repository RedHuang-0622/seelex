//go:build windows

package hubwire

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"time"
)

const (
	errorFileNotFound = syscall.Errno(2)
	errorPipeBusy     = syscall.Errno(231)

	closeBudget         = 2 * time.Second
	closeCancelInterval = 2 * time.Millisecond
)

var cancelIoEx = syscall.NewLazyDLL("kernel32.dll").NewProc("CancelIoEx")

func dialPipe(ctx context.Context, path string, timeout time.Duration) (io.ReadWriteCloser, error) {
	deadline := time.Now().Add(timeout)
	for {
		name, err := syscall.UTF16PtrFromString(path)
		if err != nil {
			return nil, fmt.Errorf("hubwire: dial %q: %w", path, err)
		}
		handle, err := syscall.CreateFile(
			name,
			syscall.GENERIC_READ|syscall.GENERIC_WRITE,
			0,
			nil,
			syscall.OPEN_EXISTING,
			syscall.FILE_FLAG_OVERLAPPED,
			0,
		)
		if err == nil {
			return os.NewFile(uintptr(handle), path), nil
		}
		if !errors.Is(err, errorFileNotFound) && !errors.Is(err, errorPipeBusy) {
			return nil, fmt.Errorf("hubwire: dial %q: %w", path, err)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("hubwire: dial %q timeout after %s: %w", path, timeout, err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func splitDuplex(conn io.ReadWriteCloser) (io.Reader, io.Writer, io.Closer, error) {
	file, ok := conn.(*os.File)
	if !ok {
		return conn, conn, nil, nil
	}
	process, err := syscall.GetCurrentProcess()
	if err != nil {
		return conn, conn, nil, err
	}
	var duplicate syscall.Handle
	err = syscall.DuplicateHandle(
		process,
		syscall.Handle(file.Fd()),
		process,
		&duplicate,
		0,
		false,
		syscall.DUPLICATE_SAME_ACCESS,
	)
	if err != nil {
		return conn, conn, nil, err
	}
	writeSide := os.NewFile(uintptr(duplicate), file.Name()+"#write")
	if writeSide == nil {
		_ = syscall.CloseHandle(duplicate)
		return conn, conn, nil, os.ErrInvalid
	}
	return file, writeSide, writeSide, nil
}

func defaultPipePath() string {
	return `\\.\pipe\seelex-hub`
}

func pipeHandleOf(conn io.ReadWriteCloser) uintptr {
	file, ok := conn.(*os.File)
	if !ok {
		return 0
	}
	raw, err := file.SyscallConn()
	if err != nil {
		return 0
	}
	var handle uintptr
	if err := raw.Control(func(h uintptr) { handle = h }); err != nil {
		return 0
	}
	return handle
}

func closeConnection(conn io.Closer, handle uintptr, logf func(format string, args ...any)) {
	if conn == nil {
		return
	}
	if handle == 0 {
		_ = conn.Close()
		return
	}
	closed := make(chan struct{})
	go func() {
		_ = conn.Close()
		close(closed)
	}()
	ticker := time.NewTicker(closeCancelInterval)
	defer ticker.Stop()
	budget := time.NewTimer(closeBudget)
	defer budget.Stop()
	for {
		select {
		case <-closed:
			return
		case <-ticker.C:
			_, _, _ = cancelIoEx.Call(handle, 0)
		case <-budget.C:
			if logf != nil {
				logf("关闭板连接超时（%s）：挂起的读仍未被打断（对端静默），句柄交后台回收", closeBudget)
			}
			return
		}
	}
}
