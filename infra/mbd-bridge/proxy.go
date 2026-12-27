package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const maxTextBytes = 40_000

// proxy forwards newline-delimited JSON-RPC from stdin to OMEdit's
// Streamable-HTTP endpoint and rewrites two things on the way back:
//
//   - tools/list is filtered to the configured allowlist (35 schemas = ~26 KB
//     of permanent context otherwise),
//   - image content is written to disk and replaced by its path, because
//     Seelex renders non-text MCP content with fmt.Sprintf("%v") and would
//     otherwise paste a base64 blob into the prompt.
type proxy struct {
	url     string
	tools   map[string]bool
	outDir  string
	client  *http.Client
	maxText int
}

func newProxy(cfg Config) *proxy {
	allow := make(map[string]bool, len(cfg.Tools))
	for _, name := range cfg.Tools {
		allow[name] = true
	}
	return &proxy{
		url:     mcpURL(cfg.MCPPort),
		tools:   allow,
		outDir:  cfg.OutputDir,
		client:  &http.Client{Timeout: 120 * time.Second},
		maxText: maxTextBytes,
	}
}

// forward performs one round trip. The payload is passed through unchanged so
// bridge upgrades never need to track MCP protocol revisions.
func (p *proxy) forward(payload []byte) ([]byte, error) {
	req, err := http.NewRequest(http.MethodPost, p.url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("OMEdit MCP unreachable at %s: %w", p.url, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusAccepted || len(bytes.TrimSpace(body)) == 0 {
		var noResponse []byte
		return noResponse, nil // notification: no response expected
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("OMEdit MCP returned HTTP %d: %s", resp.StatusCode, truncate(string(body), 300))
	}

	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(contentType, "text/event-stream") {
		body = lastSSEData(body)
		if body == nil {
			var noResponse []byte
			return noResponse, nil // SSE stream carried no data event
		}
	}
	return body, nil
}

func lastSSEData(body []byte) []byte {
	var last []byte
	for _, line := range bytes.Split(body, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if bytes.HasPrefix(line, []byte("data:")) {
			last = bytes.TrimSpace(line[len("data:"):])
		}
	}
	return last
}

// rewrite applies the allowlist and materializes images. It is a no-op for
// methods it does not understand.
func (p *proxy) serve(in io.Reader, out io.Writer) error {
	reader := bufio.NewReaderSize(in, 1<<20)
	writer := bufio.NewWriter(out)
	defer writer.Flush()

	for {
		line, err := reader.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			payload := bytes.TrimSpace(line)
			method := requestMethod(payload)
			resp, ferr := p.forward(payload)
			if ferr != nil {
				resp = errorResponse(payload, ferr.Error())
			} else if resp != nil {
				resp = p.rewrite(method, payload, resp)
			}
			if resp != nil {
				if _, werr := writer.Write(append(resp, '\n')); werr != nil {
					return werr
				}
				if ferr := writer.Flush(); ferr != nil {
					return ferr
				}
			}
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

func requestMethod(payload []byte) string {
	var envelope struct {
		Method string `json:"method"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return ""
	}
	return envelope.Method
}
