package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// serveStub answers the MCP handshake with an empty tool list. It exists so a
// plugin whose external dependency is missing still attaches: Seelex rolls back
// the whole plugin when any of its MCP servers fails, which would otherwise
// turn "FreeCAD is not installed" into "modelling does not work either".
//
// The reason travels in `initialize.instructions`, the only in-band place a
// client surfaces to the model without inventing a fake tool.
func serveStub(in io.Reader, out io.Writer, instructions string) error {
	reader := bufio.NewReaderSize(in, 1<<16)
	writer := bufio.NewWriter(out)
	defer writer.Flush()

	for {
		line, err := reader.ReadBytes('\n')
		if payload := bytes.TrimSpace(line); len(payload) > 0 {
			if resp := stubResponse(payload, instructions); resp != nil {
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

func stubResponse(payload []byte, instructions string) []byte {
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if err := json.Unmarshal(payload, &req); err != nil {
		return nil
	}
	if len(req.ID) == 0 { // notification: never answered
		return nil
	}

	reply := func(result any) []byte {
		raw, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": req.ID, "result": result,
		})
		return raw
	}

	switch req.Method {
	case "initialize":
		return reply(map[string]any{
			"protocolVersion": "2025-11-25",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{
				"name": "mbd-bridge", "version": "1",
				"title": "MBD Studio (degraded)",
			},
			"instructions": instructions,
		})
	case "ping":
		return reply(map[string]any{})
	case "tools/list":
		return reply(map[string]any{"tools": []any{}})
	case "tools/call":
		raw, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": req.ID,
			"error": map[string]any{
				"code":    -32601,
				"message": fmt.Sprintf("no tools available: %s", oneLine(instructions)),
			},
		})
		return raw
	default:
		raw, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": req.ID,
			"error": map[string]any{
				"code":    -32601,
				"message": fmt.Sprintf("method not found: %s", req.Method),
			},
		})
		return raw
	}
}

func oneLine(s string) string {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if r == '\n' || r == '\r' {
			r = ' '
		}
		out = append(out, r)
	}
	return string(out)
}
