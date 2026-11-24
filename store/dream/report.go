package dream

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// SkipItem 记录在归并或校验阶段被跳过的候选记忆及原因。
type SkipItem struct {
	ID     string `json:"id"`
	Title  string `json:"title,omitempty"`
	Reason string `json:"reason"`
}

// RunReport 记录单次 Dream 运行的落盘摘要（run.json 与 report.md）。
type RunReport struct {
	DreamID    string     `json:"dream_id"`
	Scope      string     `json:"scope"`
	Trigger    string     `json:"trigger"`
	WindowHash string     `json:"window_hash"`
	Sessions   []string   `json:"sessions,omitempty"`
	Partial    bool       `json:"partial"`
	Added      []string   `json:"added,omitempty"`
	Updated    []string   `json:"updated,omitempty"`
	Inbox      []string   `json:"inbox,omitempty"`
	Removed    []string   `json:"removed,omitempty"`
	Skipped    []SkipItem `json:"skipped,omitempty"`
	UsedCalls  int        `json:"used_calls"`
	UsedTokens int        `json:"used_tokens"`
	DurationMS int64      `json:"duration_ms"`
	ReportPath string     `json:"report_path,omitempty"`
	Rollbacked bool       `json:"rollbacked"`
	StartedAt  time.Time  `json:"started_at,omitempty"`
	FinishedAt time.Time  `json:"finished_at,omitempty"`
}

// SaveRunReportAtomic 原子写入 `runs/<dream_id>/run.json` 与人读 `runs/<dream_id>/report.md`。
func SaveRunReportAtomic(baseDir, scope string, report RunReport) (jsonPath string, mdPath string, err error) {
	normalized, err := NormalizeScope(scope)
	if err != nil {
		return "", "", err
	}
	dreamID := strings.TrimSpace(report.DreamID)
	if dreamID == "" {
		return "", "", errors.New("dream: dream_id 不能为空")
	}
	report.DreamID = dreamID
	if report.Scope == "" {
		report.Scope = normalized
	}

	runDir := RunDir(baseDir, normalized, dreamID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return "", "", err
	}

	jsonPath = filepath.Join(runDir, RunJSONFile)
	mdPath = filepath.Join(runDir, ReportMDFile)
	if report.ReportPath == "" {
		report.ReportPath = mdPath
	}

	mdContent := renderReportMarkdown(report)
	if err := storeroot.WriteAtomic(mdPath, []byte(mdContent), 0o600); err != nil {
		return "", "", err
	}

	rawJSON, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return "", "", fmt.Errorf("dream: encode run report: %w", err)
	}
	rawJSON = append(rawJSON, '\n')
	if err := storeroot.WriteAtomic(jsonPath, rawJSON, 0o600); err != nil {
		return "", "", err
	}
	return jsonPath, mdPath, nil
}

// LoadRunReport 按 DreamID 读取 `runs/<dream_id>/run.json`（缺失返回 fs.ErrNotExist）。
func LoadRunReport(baseDir, scope, dreamID string) (RunReport, error) {
	normalized, err := NormalizeScope(scope)
	if err != nil {
		return RunReport{}, err
	}
	dreamID = strings.TrimSpace(dreamID)
	if dreamID == "" {
		return RunReport{}, errors.New("dream: dream_id 不能为空")
	}
	path := filepath.Join(RunDir(baseDir, normalized, dreamID), RunJSONFile)
	raw, err := storeroot.ReadSharedFile(path)
	if err != nil {
		return RunReport{}, err
	}
	var report RunReport
	if err := json.Unmarshal(raw, &report); err != nil {
		return RunReport{}, fmt.Errorf("dream: decode run report: %w", err)
	}
	return report, nil
}

func renderReportMarkdown(r RunReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Dream Report: %s\n\n", r.DreamID)
	fmt.Fprintf(&b, "- Scope: `%s`\n", r.Scope)
	fmt.Fprintf(&b, "- Trigger: `%s`\n", r.Trigger)
	fmt.Fprintf(&b, "- WindowHash: `%s`\n", r.WindowHash)
	fmt.Fprintf(&b, "- Partial: `%t`\n", r.Partial)
	fmt.Fprintf(&b, "- Calls / Tokens / Duration: `%d` / `%d` / `%dms`\n", r.UsedCalls, r.UsedTokens, r.DurationMS)
	fmt.Fprintf(&b, "- Rollback: `/dream rollback %s`\n\n", r.DreamID)

	writeIDSection(&b, "Scanned Sessions", r.Sessions)
	writeIDSection(&b, "Added", r.Added)
	writeIDSection(&b, "Updated", r.Updated)
	writeIDSection(&b, "Inbox (Inferred)", r.Inbox)
	writeIDSection(&b, "Removed", r.Removed)

	b.WriteString("## Skipped\n\n")
	if len(r.Skipped) == 0 {
		b.WriteString("_None_\n\n")
	} else {
		for _, item := range r.Skipped {
			if item.Title != "" {
				fmt.Fprintf(&b, "- `%s` (%s): `%s`\n", item.ID, item.Title, item.Reason)
			} else {
				fmt.Fprintf(&b, "- `%s`: `%s`\n", item.ID, item.Reason)
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func writeIDSection(b *strings.Builder, title string, items []string) {
	fmt.Fprintf(b, "## %s (%d)\n\n", title, len(items))
	if len(items) == 0 {
		b.WriteString("_None_\n\n")
		return
	}
	for _, item := range items {
		fmt.Fprintf(b, "- `%s`\n", item)
	}
	b.WriteByte('\n')
}
