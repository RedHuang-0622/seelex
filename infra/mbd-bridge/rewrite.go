package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

func (p *proxy) rewrite(method string, req, resp []byte) []byte {
	if len(resp) == 0 {
		return resp
	}
	switch method {
	case "tools/list":
		return p.filterTools(resp)
	case "tools/call":
		if name, ok := toolCallName(req); ok && !p.tools[name] {
			return errorResponse(req, fmt.Sprintf(
				"tool %q is not exposed by the openmodelica plugin; allowed: %s",
				name, strings.Join(sortedTools(p.tools), ", ")))
		}
		return p.materialize(resp)
	default:
		return resp
	}
}

func (p *proxy) filterTools(resp []byte) []byte {
	var envelope map[string]any
	if err := json.Unmarshal(resp, &envelope); err != nil {
		return resp
	}
	result, ok := envelope["result"].(map[string]any)
	if !ok {
		return resp
	}
	rawTools, ok := result["tools"].([]any)
	if !ok {
		return resp
	}
	kept := make([]any, 0, len(rawTools))
	for _, item := range rawTools {
		tool, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name, _ := tool["name"].(string)
		if p.tools[name] {
			kept = append(kept, item)
		}
	}
	result["tools"] = kept
	out, err := json.Marshal(envelope)
	if err != nil {
		return resp
	}
	return out
}

func (p *proxy) materialize(resp []byte) []byte {
	var envelope map[string]any
	if err := json.Unmarshal(resp, &envelope); err != nil {
		return resp
	}
	result, ok := envelope["result"].(map[string]any)
	if !ok {
		return resp
	}
	rawContent, ok := result["content"].([]any)
	if !ok {
		return resp
	}

	if err := os.MkdirAll(p.outDir, 0o755); err != nil {
		result["content"] = []any{map[string]any{
			"type": "text", "text": fmt.Sprintf("[image not saved: %v]", err)}}
		out, _ := json.Marshal(envelope)
		return out
	}

	rewritten := make([]any, 0, len(rawContent))
	for index, item := range rawContent {
		entry, ok := item.(map[string]any)
		if !ok {
			rewritten = append(rewritten, item)
			continue
		}
		switch entry["type"] {
		case "image":
			rewritten = append(rewritten, map[string]any{
				"type": "text", "text": p.saveImage(entry, index)})
		case "text":
			text, _ := entry["text"].(string)
			if len(text) > p.maxText {
				total := len(text)
				text = truncate(text, p.maxText) +
					fmt.Sprintf("\n...[truncated, %d bytes total]", total)
			}
			entry["text"] = text
			rewritten = append(rewritten, entry)
		default:
			rewritten = append(rewritten, item)
		}
	}
	result["content"] = rewritten
	out, err := json.Marshal(envelope)
	if err != nil {
		return resp
	}
	return out
}

func (p *proxy) saveImage(entry map[string]any, index int) string {
	encoded, _ := entry["data"].(string)
	mime, _ := entry["mimeType"].(string)
	ext := "png"
	if slash := strings.LastIndex(mime, "/"); slash >= 0 && slash+1 < len(mime) {
		ext = mime[slash+1:]
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return fmt.Sprintf("[image dropped: invalid base64: %v]", err)
	}
	name := fmt.Sprintf("omedit-%s-%d.%s", time.Now().Format("20060102-150405"), index, ext)
	path := filepath.Join(p.outDir, name)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return fmt.Sprintf("[image dropped: %v]", err)
	}
	return fmt.Sprintf("[image saved] %s (%s, %d bytes)", path, mime, len(raw))
}

func toolCallName(req []byte) (string, bool) {
	var envelope struct {
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	if err := json.Unmarshal(req, &envelope); err != nil {
		return "", false
	}
	return envelope.Params.Name, envelope.Params.Name != ""
}

func errorResponse(req []byte, message string) []byte {
	var envelope struct {
		ID json.RawMessage `json:"id"`
	}
	_ = json.Unmarshal(req, &envelope)
	id := envelope.ID
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	out, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": -32601, "message": message},
	})
	return out
}

func sortedTools(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for name := range set {
		out = append(out, name)
	}
	sortStrings(out)
	return out
}

// truncate cuts at a rune boundary so multi-byte text never ends mid-character.
func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// serve is the stdio loop. Requests are handled serially: a modelling session
// issues one tool call at a time, and serial handling keeps ordering trivial.
