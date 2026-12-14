package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// cdpRequest / cdpResponse 是 Chrome DevTools Protocol 的最小 JSON-RPC 信封。
type cdpRequest struct {
	ID        int64           `json:"id"`
	Method    string          `json:"method"`
	Params    json.RawMessage `json:"params,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
}

type cdpResponse struct {
	ID        int64           `json:"id"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *cdpError       `json:"error,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
}

type cdpError struct {
	Code    int64  `json:"code"`
	Message string `json:"message"`
}

func (e *cdpError) Error() string {
	return fmt.Sprintf("cdp error %d: %s", e.Code, e.Message)
}

// CDPClient 封装与 Chrome DevTools WebSocket 端点的并发安全通信。
type CDPClient struct {
	conn   *websocket.Conn
	nextID atomic.Int64

	writeMu sync.Mutex
	pendMu  sync.Mutex
	pending map[int64]chan cdpResponse

	closed chan struct{}
	once   sync.Once
}

// DialCDP 建立到指定 ws:// 调试端点的 CDP 连接。
func DialCDP(ctx context.Context, wsURL string) (*CDPClient, error) {
	dialer := websocket.Dialer{
		HandshakeTimeout: 10 * time.Second,
	}
	conn, _, err := dialer.DialContext(ctx, wsURL, http.Header{})
	if err != nil {
		return nil, fmt.Errorf("browser cdp dial: %w", err)
	}
	c := &CDPClient{
		conn:    conn,
		pending: make(map[int64]chan cdpResponse),
		closed:  make(chan struct{}),
	}
	go c.readLoop()
	return c, nil
}

func (c *CDPClient) readLoop() {
	defer c.Close()
	for {
		_, data, err := c.conn.ReadMessage()
		if err != nil {
			return
		}
		var msg cdpResponse
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		if msg.ID == 0 {
			continue
		}
		c.pendMu.Lock()
		ch, ok := c.pending[msg.ID]
		if ok {
			delete(c.pending, msg.ID)
		}
		c.pendMu.Unlock()
		if ok {
			ch <- msg
			close(ch)
		}
	}
}

// Call 发送一个 CDP 方法调用并等待响应。
func (c *CDPClient) Call(ctx context.Context, sessionID, method string, params any, out any) error {
	select {
	case <-c.closed:
		return errors.New("browser cdp connection closed")
	default:
	}

	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		rawParams = b
	}

	id := c.nextID.Add(1)
	ch := make(chan cdpResponse, 1)
	c.pendMu.Lock()
	c.pending[id] = ch
	c.pendMu.Unlock()

	req := cdpRequest{
		ID:        id,
		Method:    method,
		Params:    rawParams,
		SessionID: sessionID,
	}
	c.writeMu.Lock()
	err := c.conn.WriteJSON(req)
	c.writeMu.Unlock()
	if err != nil {
		c.pendMu.Lock()
		delete(c.pending, id)
		c.pendMu.Unlock()
		return err
	}

	select {
	case <-ctx.Done():
		c.pendMu.Lock()
		delete(c.pending, id)
		c.pendMu.Unlock()
		return ctx.Err()
	case <-c.closed:
		return errors.New("browser cdp connection closed")
	case resp, ok := <-ch:
		if !ok {
			return errors.New("browser cdp response channel closed")
		}
		if resp.Error != nil {
			return resp.Error
		}
		if out != nil && len(resp.Result) > 0 {
			if err := json.Unmarshal(resp.Result, out); err != nil {
				return err
			}
		}
		return nil
	}
}

// Close 关闭底层 WebSocket 连接并唤醒所有等待中的调用。
func (c *CDPClient) Close() error {
	var err error
	c.once.Do(func() {
		close(c.closed)
		err = c.conn.Close()
		c.pendMu.Lock()
		for id, ch := range c.pending {
			close(ch)
			delete(c.pending, id)
		}
		c.pendMu.Unlock()
	})
	return err
}
