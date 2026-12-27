package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// ReportsFile 是作用域收敛审计报告的追加式 JSONL 文件。
const ReportsFile = "consolidation_reports.jsonl"

// ReportsPath 返回作用域收敛审计报告文件路径。
func ReportsPath(baseDir, scope string) string {
	return filepath.Join(Dir(baseDir, scope), ReportsFile)
}

// AppendReport 在 OS 短排他锁保护下追加一条收敛审计报告。
func AppendReport(ctx context.Context, baseDir, scope string, report dto.MemoryConsolidationReport) error {
	normalized, err := NormalizeScope(scope)
	if err != nil {
		return err
	}
	base := strings.TrimSpace(baseDir)
	if base == "" {
		return fmt.Errorf("memory: %s 记忆缺少落点目录", normalized)
	}
	if strings.TrimSpace(report.ConsolidationID) == "" {
		return errors.New("memory: report consolidation_id 不能为空")
	}
	if report.Scope == "" {
		report.Scope = normalized
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		return fmt.Errorf("memory: 编码收敛报告失败: %w", err)
	}

	ledger := LedgerPath(base, normalized)
	mutex := lockFor(ledger)
	mutex.Lock()
	defer mutex.Unlock()

	return storeroot.WithFileLock(ctx, LockPath(base, normalized), func() error {
		path := ReportsPath(base, normalized)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return fmt.Errorf("memory: 建报告目录失败: %w", err)
		}
		return appendRow(path, encoded)
	})
}

// ListReports 读取作用域收敛审计报告（按最新优先返回，limit <= 0 返回全部；文件缺失返回 nil, nil）。
func ListReports(baseDir, scope string, limit int) ([]dto.MemoryConsolidationReport, error) {
	normalized, err := NormalizeScope(scope)
	if err != nil {
		return nil, err
	}
	raw, err := storeroot.ReadSharedFile(ReportsPath(baseDir, normalized))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []dto.MemoryConsolidationReport{}, nil
		}
		return nil, fmt.Errorf("memory: 读取收敛报告失败: %w", err)
	}
	lines := strings.Split(string(raw), "\n")
	reports := make([]dto.MemoryConsolidationReport, 0, len(lines))
	for idx, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		var rep dto.MemoryConsolidationReport
		if err := json.Unmarshal([]byte(trimmed), &rep); err != nil {
			if idx == len(lines)-1 {
				break // 忽略崩溃残尾
			}
			return nil, fmt.Errorf("memory: 收敛报告第 %d 行不是合法 JSON: %w", idx+1, err)
		}
		reports = append(reports, rep)
	}
	// 倒序（最新优先）
	for i, j := 0, len(reports)-1; i < j; i, j = i+1, j-1 {
		reports[i], reports[j] = reports[j], reports[i]
	}
	if limit > 0 && len(reports) > limit {
		reports = reports[:limit]
	}
	return reports, nil
}

// LastReport 返回作用域最近一次收敛审计报告（不存在返回 nil, nil）。
func LastReport(baseDir, scope string) (*dto.MemoryConsolidationReport, error) {
	reports, err := ListReports(baseDir, scope, 1)
	if err != nil || len(reports) == 0 {
		return nil, err
	}
	copied := reports[0]
	return &copied, nil
}
