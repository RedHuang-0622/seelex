package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// TelemetryTopologySnapshot supplies lightweight Hub-owned counts (running
// sessions & LRU pool) merged into outgoing telemetry frames without touching
// any business hot-path lock.
type TelemetryTopologySnapshot struct {
	RunningSessions int
	LRUCurrent      int
	LRULimit        int
}

// TelemetrySidecarManager manages the lifecycle of the independent external
// telemetry monitor process (builtin or user custom script). When disabled, no
// child process runs and zero sampling overhead is incurred. Outgoing NDJSON
// frames are forwarded via the injected publish callback (Hub Fanout broadcast).
type TelemetrySidecarManager struct {
	mu            sync.Mutex
	cfg           dto.TelemetryConfig
	builtinScript string
	hubPipe       string
	topologyFn    func() TelemetryTopologySnapshot
	publishFn     func(dto.TelemetrySample)

	cancel  context.CancelFunc
	done    chan struct{}
	pid     atomic.Int64
	seq     atomic.Uint64
	last    *dto.TelemetrySample
	ttftMS  *float64
	cachePc *float64
}

// NewTelemetrySidecarManager constructs a manager bound to Hub's broadcast port.
func NewTelemetrySidecarManager(
	builtinScript string,
	hubPipe string,
	topologyFn func() TelemetryTopologySnapshot,
	publishFn func(dto.TelemetrySample),
) *TelemetrySidecarManager {
	return &TelemetrySidecarManager{
		builtinScript: builtinScript,
		hubPipe:       hubPipe,
		topologyFn:    topologyFn,
		publishFn:     publishFn,
	}
}

// RecordTurnMetrics records the latest turn TTFT (ms) and prompt cache hit rate (%).
func (m *TelemetrySidecarManager) RecordTurnMetrics(ttftMS, cacheHitPct float64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	t := ttftMS
	c := cacheHitPct
	m.ttftMS = &t
	m.cachePc = &c
	m.mu.Unlock()
}

// RecordTTFT records only the latest turn TTFT (ms) without overwriting cache hit rate.
func (m *TelemetrySidecarManager) RecordTTFT(ttftMS float64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	t := ttftMS
	m.ttftMS = &t
	m.mu.Unlock()
}

// RecordCacheHit records only the latest prompt cache hit rate (%) without overwriting TTFT.
func (m *TelemetrySidecarManager) RecordCacheHit(cacheHitPct float64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	c := cacheHitPct
	m.cachePc = &c
	m.mu.Unlock()
}

// Config returns the active normalized configuration.
func (m *TelemetrySidecarManager) Config() dto.TelemetryConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// SidecarPID returns the running external monitor PID, or 0 when stopped.
func (m *TelemetrySidecarManager) SidecarPID() int {
	return int(m.pid.Load())
}

// Latest returns a copy of the most recent broadcast sample, if any.
func (m *TelemetrySidecarManager) Latest() (dto.TelemetrySample, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.last == nil {
		return dto.TelemetrySample{}, false
	}
	return *m.last, true
}

// Configure applies a new TelemetryConfig, stopping any previous sidecar and
// starting a fresh external process when Enabled is true.
func (m *TelemetrySidecarManager) Configure(cfg dto.TelemetryConfig) error {
	normalized := cfg.Normalize()
	m.Stop()

	m.mu.Lock()
	m.cfg = normalized
	if !normalized.Enabled {
		m.mu.Unlock()
		return nil
	}
	cmdArgs, err := m.resolveCommandLocked(normalized)
	if err != nil {
		m.mu.Unlock()
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	m.cancel = cancel
	m.done = done
	m.mu.Unlock()

	cmd := exec.CommandContext(ctx, cmdArgs[0], cmdArgs[1:]...)
	cmd.WaitDelay = 2 * time.Second
	configureTelemetryCmd(cmd)
	env := sanitizeTelemetryEnv(os.Environ())
	cmd.Env = append(env,
		fmt.Sprintf("SEELEX_TELEMETRY_INTERVAL_MS=%d", normalized.IntervalMS),
		fmt.Sprintf("SEELEX_TELEMETRY_METRICS=%s", strings.Join(normalized.Metrics, ",")),
		fmt.Sprintf("SEELEX_HUB_PID=%d", os.Getpid()),
		fmt.Sprintf("SEELEX_HUB_PIPE=%s", m.hubPipe),
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		close(done)
		return fmt.Errorf("telemetry sidecar stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		close(done)
		return fmt.Errorf("telemetry sidecar start: %w", err)
	}
	m.pid.Store(int64(cmd.Process.Pid))

	// Ensure Stop() unblocks scanner.Scan() immediately even if a grandchild
	// process (e.g. under Windows `cmd /C`) keeps the inherited stdout pipe open.
	stopWatch := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = killTelemetryProcessTree(cmd)
			_ = stdout.Close()
		case <-stopWatch:
		}
	}()

	go func() {
		defer close(done)
		defer close(stopWatch)
		defer m.pid.Store(0)
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 16*1024), 64*1024)
		for scanner.Scan() {
			if ctx.Err() != nil {
				break
			}
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			var raw dto.TelemetrySample
			if err := json.Unmarshal([]byte(line), &raw); err != nil {
				continue
			}
			sample := m.enrichAndFilter(raw, normalized)
			m.mu.Lock()
			copied := sample
			m.last = &copied
			m.mu.Unlock()
			if m.publishFn != nil {
				m.publishFn(sample)
			}
		}
		_ = cmd.Wait()
	}()
	return nil
}

// Stop terminates the external monitor process and waits for cleanup.
func (m *TelemetrySidecarManager) Stop() {
	m.mu.Lock()
	cancel := m.cancel
	done := m.done
	m.cancel = nil
	m.done = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (m *TelemetrySidecarManager) resolveCommandLocked(cfg dto.TelemetryConfig) ([]string, error) {
	if cfg.Mode == "custom" {
		raw := strings.TrimSpace(cfg.ScriptCmd)
		if raw == "" {
			return nil, fmt.Errorf("telemetry: custom mode requires script_cmd")
		}
		if runtime.GOOS == "windows" {
			return []string{"cmd", "/C", raw}, nil
		}
		return []string{"sh", "-c", raw}, nil
	}
	script := strings.TrimSpace(m.builtinScript)
	if script == "" {
		return nil, fmt.Errorf("telemetry: builtin script path not configured")
	}
	if _, err := os.Stat(script); err != nil {
		return nil, fmt.Errorf("telemetry: builtin script unavailable (%s): %w", script, err)
	}
	return resolvePythonCommand(script)
}

func resolvePythonCommand(script string) ([]string, error) {
	if runtime.GOOS == "windows" {
		if pyBin := findRealWindowsPython(); pyBin != "" {
			return []string{pyBin, "-u", script}, nil
		}
		if path, err := exec.LookPath("py"); err == nil && !strings.Contains(strings.ToLower(path), `\microsoft\windowsapps`) {
			return []string{path, "-3", "-u", script}, nil
		}
		return nil, fmt.Errorf("telemetry: python runtime not found in PATH")
	}
	for _, bin := range []string{"python", "python3"} {
		if path, err := exec.LookPath(bin); err == nil {
			return []string{path, "-u", script}, nil
		}
	}
	return nil, fmt.Errorf("telemetry: python runtime not found in PATH")
}

// findRealWindowsPython scans PATH skipping Microsoft Store WindowsApps stubs
// that fail with access errors when executed from subprocesses.
func findRealWindowsPython() string {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" || strings.Contains(strings.ToLower(dir), `\microsoft\windowsapps`) {
			continue
		}
		for _, name := range []string{"python.exe", "python3.exe"} {
			candidate := filepath.Join(dir, name)
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate
			}
		}
	}
	return ""
}

// sanitizeTelemetryEnv ensures custom commands like `python my_script.py` on
// Windows resolve to a real Python interpreter rather than WindowsApps stubs.
func sanitizeTelemetryEnv(base []string) []string {
	if runtime.GOOS != "windows" {
		return base
	}
	pyBin := findRealWindowsPython()
	if pyBin == "" {
		return base
	}
	pyDir := filepath.Dir(pyBin)
	out := make([]string, 0, len(base))
	replaced := false
	for _, kv := range base {
		if len(kv) >= 5 && strings.EqualFold(kv[:5], "PATH=") {
			out = append(out, kv[:5]+pyDir+string(os.PathListSeparator)+kv[5:])
			replaced = true
		} else {
			out = append(out, kv)
		}
	}
	if !replaced {
		out = append(out, "PATH="+pyDir)
	}
	return out
}

func (m *TelemetrySidecarManager) enrichAndFilter(raw dto.TelemetrySample, cfg dto.TelemetryConfig) dto.TelemetrySample {
	out := dto.TelemetrySample{
		Seq:        m.seq.Add(1),
		At:         raw.At,
		Source:     cfg.Mode,
		SidecarPID: int(m.pid.Load()),
	}
	if out.At.IsZero() {
		out.At = time.Now().UTC()
	}

	m.mu.Lock()
	ttft := m.ttftMS
	cache := m.cachePc
	m.mu.Unlock()

	if cfg.HasMetric(dto.TelemetryMetricTTFT) {
		if raw.TTFTMS != nil {
			out.TTFTMS = raw.TTFTMS
		} else if ttft != nil {
			v := *ttft
			out.TTFTMS = &v
		}
	}
	if cfg.HasMetric(dto.TelemetryMetricCacheHit) {
		if raw.CacheHitPct != nil {
			out.CacheHitPct = raw.CacheHitPct
		} else if cache != nil {
			v := *cache
			out.CacheHitPct = &v
		}
	}

	var topo TelemetryTopologySnapshot
	if m.topologyFn != nil {
		topo = m.topologyFn()
	}
	if cfg.HasMetric(dto.TelemetryMetricRunningSessions) {
		v := topo.RunningSessions
		if raw.RunningSessions != nil {
			v = *raw.RunningSessions
		}
		out.RunningSessions = &v
	}
	if cfg.HasMetric(dto.TelemetryMetricLRUPool) {
		if raw.LRUPool != nil {
			out.LRUPool = raw.LRUPool
		} else if topo.LRULimit > 0 || topo.LRUCurrent > 0 {
			out.LRUPool = &dto.TelemetryLRUSample{Current: topo.LRUCurrent, Limit: topo.LRULimit}
		}
	}
	if raw.Memory != nil {
		mem := &dto.TelemetryMemorySample{}
		anyMem := false
		if cfg.HasMetric(dto.TelemetryMetricHubMem) && raw.Memory.HubMB != nil {
			mem.HubMB = raw.Memory.HubMB
			anyMem = true
		}
		if cfg.HasMetric(dto.TelemetryMetricGUIMem) && raw.Memory.GUIMB != nil {
			mem.GUIMB = raw.Memory.GUIMB
			anyMem = true
		}
		if cfg.HasMetric(dto.TelemetryMetricDotMem) && raw.Memory.DotMB != nil {
			mem.DotMB = raw.Memory.DotMB
			anyMem = true
		}
		if cfg.HasMetric(dto.TelemetryMetricPerSessionMem) && len(raw.Memory.SessionsMB) > 0 {
			mem.SessionsMB = raw.Memory.SessionsMB
			anyMem = true
		}
		if anyMem {
			out.Memory = mem
		}
	}
	return out
}
