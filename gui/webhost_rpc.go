package gui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"time"
)

func (wh *WebHost) handleBridgeRPC(w http.ResponseWriter, r *http.Request) {
	if !wh.authorizeAPI(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	methodName := strings.TrimPrefix(r.URL.Path, "/api/bridge/")
	if methodName == "" || strings.Contains(methodName, "/") {
		writeBridgeRPC(w, http.StatusNotFound, nil, "unknown bridge method")
		return
	}
	method, ok := wh.methods[methodName]
	if !ok {
		writeBridgeRPC(w, http.StatusNotFound, nil, fmt.Sprintf("unknown bridge method %q", methodName))
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, maxWebRPCBodyBytes))
	if err != nil {
		writeBridgeRPC(w, http.StatusBadRequest, nil, fmt.Sprintf("read body: %v", err))
		return
	}
	var req struct {
		Args []json.RawMessage `json:"args"`
	}
	if len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			writeBridgeRPC(w, http.StatusBadRequest, nil, fmt.Sprintf("invalid json: %v", err))
			return
		}
	}

	numIn := method.Type.NumIn() - 1
	if len(req.Args) != numIn {
		writeBridgeRPC(w, http.StatusBadRequest, nil, fmt.Sprintf("method %s expects %d args, got %d", methodName, numIn, len(req.Args)))
		return
	}
	callArgs := make([]reflect.Value, 1+numIn)
	callArgs[0] = reflect.ValueOf(wh.bridge)
	for i := 0; i < numIn; i++ {
		argPtr := reflect.New(method.Type.In(i + 1))
		raw := bytes.TrimSpace(req.Args[i])
		if len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
			if err := json.Unmarshal(raw, argPtr.Interface()); err != nil {
				writeBridgeRPC(w, http.StatusBadRequest, nil, fmt.Sprintf("arg %d decode: %v", i, err))
				return
			}
		}
		callArgs[i+1] = argPtr.Elem()
	}

	outs := method.Func.Call(callArgs)
	result, errStr := unpackBridgeOutputs(method.Type, outs)
	writeBridgeRPC(w, http.StatusOK, result, errStr)
}

func (wh *WebHost) handleEvents(w http.ResponseWriter, r *http.Request) {
	if !wh.authorizeAPI(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	sub := wh.addSubscriber()
	defer wh.removeSubscriber(sub)

	if _, err := io.WriteString(w, ": connected\n\n"); err != nil {
		return
	}
	flusher.Flush()

	ticker := time.NewTicker(wh.heartbeat)
	defer ticker.Stop()

	for {
		if sub.overflow.CompareAndSwap(true, false) {
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", eventName, `{"kind":"resync.required","payload":{"reason":"sse_buffer_overflow"}}`); err != nil {
				return
			}
			flusher.Flush()
		}
		select {
		case <-r.Context().Done():
			return
		case msg, open := <-sub.ch:
			if !open {
				return
			}
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", msg.event, msg.data); err != nil {
				return
			}
			flusher.Flush()
		case <-ticker.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (wh *WebHost) watchFrontendDir(ctx context.Context) {
	prev := snapshotWatchedAssets(wh.frontendDir)
	ticker := time.NewTicker(wh.watchPoll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			next := snapshotWatchedAssets(wh.frontendDir)
			if watchedAssetsChanged(prev, next) {
				prev = next
				wh.Emit(ctx, webReloadEvent, map[string]string{"reason": "file_changed"})
			}
		}
	}
}

type watchedFileStamp struct {
	modUnixNano int64
	size        int64
}

func snapshotWatchedAssets(root string) map[string]watchedFileStamp {
	stamps := make(map[string]watchedFileStamp)
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if p != root && (strings.HasPrefix(name, ".") || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		switch strings.ToLower(filepath.Ext(d.Name())) {
		case ".js", ".css", ".html":
			info, statErr := d.Info()
			if statErr != nil {
				return nil
			}
			rel, relErr := filepath.Rel(root, p)
			if relErr != nil {
				return nil
			}
			stamps[rel] = watchedFileStamp{
				modUnixNano: info.ModTime().UnixNano(),
				size:        info.Size(),
			}
		}
		return nil
	})
	return stamps
}

func watchedAssetsChanged(prev, next map[string]watchedFileStamp) bool {
	if len(prev) != len(next) {
		return true
	}
	for k, v := range next {
		if old, ok := prev[k]; !ok || old != v {
			return true
		}
	}
	return false
}

func collectBridgeRPCMethods() map[string]reflect.Method {
	bridgeType := reflect.TypeOf(&Bridge{})
	methods := make(map[string]reflect.Method, bridgeType.NumMethod())
	for i := 0; i < bridgeType.NumMethod(); i++ {
		m := bridgeType.Method(i)
		switch m.Name {
		case "Start", "Stop", "SetQuitHandler":
			continue
		}
		if m.Type.NumOut() > 2 {
			continue
		}
		methods[m.Name] = m
	}
	return methods
}

func unpackBridgeOutputs(sig reflect.Type, outs []reflect.Value) (any, string) {
	errType := reflect.TypeOf((*error)(nil)).Elem()
	switch len(outs) {
	case 0:
		return nil, ""
	case 1:
		if sig.Out(0).Implements(errType) {
			if !outs[0].IsNil() {
				return nil, outs[0].Interface().(error).Error()
			}
			return nil, ""
		}
		return outs[0].Interface(), ""
	case 2:
		if sig.Out(1).Implements(errType) && !outs[1].IsNil() {
			return nil, outs[1].Interface().(error).Error()
		}
		return outs[0].Interface(), ""
	default:
		return nil, "unsupported return arity"
	}
}

func writeBridgeRPC(w http.ResponseWriter, status int, result any, errMsg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		Result any    `json:"result"`
		Error  string `json:"error,omitempty"`
	}{
		Result: result,
		Error:  errMsg,
	})
}

func setStaticContentType(w http.ResponseWriter, urlPath string) {
	ext := strings.ToLower(path.Ext(urlPath))
	switch ext {
	case ".js", ".mjs":
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case ".css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case ".html", "":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	case ".svg":
		w.Header().Set("Content-Type", "image/svg+xml")
	case ".json":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	}
}
