package memorydapp

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/RedHuang-0622/seelex/boot/shared"
)

const defaultShutdownTimeout = 10 * time.Second

// App 封装 seelex-memoryd 的完整运行生命周期：Run → Serve（含信号捕获）→ Shutdown。
type App struct {
	opts   Options
	server *Server
	mu     sync.Mutex
	unix   string
}

// Run 校验参数并装配 seelex-memoryd 应用实例（不启动监听，由 Serve 开启服务循环）。
func Run(opts Options) (*App, error) {
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.ErrOut == nil {
		opts.ErrOut = os.Stderr
	}
	if strings.TrimSpace(opts.Addr) == "" && opts.Listener == nil {
		opts.Addr = DefaultAddr
	}
	srv, err := BuildServer(opts)
	if err != nil {
		return nil, err
	}
	return &App{
		opts:   opts,
		server: srv,
	}, nil
}

// Server 返回底层记忆守护服务实例（供进程内嵌入与测试使用）。
func (a *App) Server() *Server { return a.server }

// Health 返回本进程离线自检读数。
func (a *App) Health() shared.Health { return SelfCheck(a.opts) }

// Serve 打开监听端口、安装 SIGINT/SIGTERM 信号处理并阻塞直到优雅关闭或监听出错。
func (a *App) Serve() error {
	ln := a.opts.Listener
	if ln == nil {
		var (
			unixPath string
			err      error
		)
		ln, unixPath, err = listenAddr(a.opts.Addr)
		if err != nil {
			return err
		}
		a.mu.Lock()
		a.unix = unixPath
		a.mu.Unlock()
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	doneCh := make(chan struct{})
	defer func() {
		signal.Stop(sigCh)
		close(doneCh)
		a.cleanupUnixSocket()
	}()

	go func() {
		select {
		case <-sigCh:
			ctx, cancel := context.WithTimeout(context.Background(), defaultShutdownTimeout)
			defer cancel()
			_ = a.Shutdown(ctx)
		case <-doneCh:
		}
	}()

	return a.server.Serve(ln)
}

// Shutdown 优雅停止监听并排空分区队列与 L2 FIFO 队列。
func (a *App) Shutdown(ctx context.Context) error {
	if a == nil || a.server == nil {
		return nil
	}
	err := a.server.Shutdown(ctx)
	a.cleanupUnixSocket()
	return err
}

func (a *App) cleanupUnixSocket() {
	a.mu.Lock()
	path := a.unix
	a.unix = ""
	a.mu.Unlock()
	if path != "" {
		_ = os.Remove(path)
	}
}

func listenAddr(addr string) (net.Listener, string, error) {
	network, target := parseNetworkAddr(addr)
	if network == "unix" {
		if dir := filepath.Dir(target); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return nil, "", fmt.Errorf("memorydapp: mkdir unix socket dir %s: %w", dir, err)
			}
		}
		_ = os.Remove(target)
		ln, err := net.Listen("unix", target)
		if err != nil {
			return nil, "", fmt.Errorf("memorydapp: listen unix %s: %w", target, err)
		}
		return ln, target, nil
	}
	ln, err := net.Listen("tcp", target)
	if err != nil {
		return nil, "", fmt.Errorf("memorydapp: listen tcp %s: %w", target, err)
	}
	return ln, "", nil
}

func parseNetworkAddr(addr string) (network, target string) {
	trimmed := strings.TrimSpace(addr)
	switch {
	case strings.HasPrefix(trimmed, "unix://"):
		return "unix", strings.TrimPrefix(trimmed, "unix://")
	case strings.HasPrefix(trimmed, "unix:"):
		return "unix", strings.TrimPrefix(trimmed, "unix:")
	default:
		return "tcp", trimmed
	}
}
