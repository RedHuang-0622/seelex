package server

import (
	"errors"
	"io"
	"strings"
	"sync"
)

// MultiListener 把多个监听端合成一个：主面（命名管道 / 域套接字）与 debug 面
// （环回 TCP）共用一个 Server、同一套帧协议与同一份方法表。
//
// 为什么不给 Server 加第二个字段：`Server.Serve` 的语义是"一个监听端的 accept
// 循环"，它已经被背压、Shutdown 顺序、写超时那些判据钉住了。把"N 个监听端"
// 压在传输层，server.go 一行不用动，判据也不用重跑一遍。
//
// 单独一个监听端时原样返回（不额外起协程）：绝大多数装配就是这一种，
// 不要为了统一去多两个 goroutine。
func MultiListener(listeners ...Listener) Listener {
	valid := make([]Listener, 0, len(listeners))
	for _, listener := range listeners {
		if listener != nil {
			valid = append(valid, listener)
		}
	}
	switch len(valid) {
	case 0:
		return nil
	case 1:
		return valid[0]
	}
	multi := &multiListener{
		listeners: valid,
		results:   make(chan multiAccept, len(valid)),
		stop:      make(chan struct{}),
	}
	for _, listener := range valid {
		go multi.pump(listener)
	}
	return multi
}

// multiAccept 是一次 accept 的结果（成功连接或失败原因）。
type multiAccept struct {
	conn io.ReadWriteCloser
	err  error
}

type multiListener struct {
	listeners []Listener
	results   chan multiAccept
	stop      chan struct{}

	closeOne sync.Once
	closeErr error
}

// pump 把一个监听端的连接搬进 results，直到该监听端关闭。
func (m *multiListener) pump(listener Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			// 关闭信号先到：那是正常退出路径，不再往 results 塞错误。
			select {
			case <-m.stop:
				return
			default:
			}
			select {
			case m.results <- multiAccept{err: err}:
			case <-m.stop:
			}
			return
		}
		select {
		case m.results <- multiAccept{conn: conn}:
		case <-m.stop:
			// 已经在关闭：新连接没人要了，必须关掉（否则句柄泄漏）。
			_ = conn.Close()
			return
		}
	}
}

func (m *multiListener) Accept() (io.ReadWriteCloser, error) {
	select {
	case result := <-m.results:
		if result.err != nil {
			if errors.Is(result.err, ErrListenerClosed) {
				return nil, ErrListenerClosed
			}
			return nil, result.err
		}
		return result.conn, nil
	case <-m.stop:
		return nil, ErrListenerClosed
	}
}

// Addr 把人可读的全部监听地址拼起来（写日志/端点文件用）。
func (m *multiListener) Addr() string {
	addrs := make([]string, 0, len(m.listeners))
	for _, listener := range m.listeners {
		addrs = append(addrs, listener.Addr())
	}
	return strings.Join(addrs, ",")
}

func (m *multiListener) Close() error {
	m.closeOne.Do(func() {
		close(m.stop)
		var failures []error
		for _, listener := range m.listeners {
			failures = append(failures, listener.Close())
		}
		m.closeErr = errors.Join(failures...)
	})
	return m.closeErr
}
