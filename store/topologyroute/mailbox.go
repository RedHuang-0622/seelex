package topologyroute

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store/internal/filelock"
)

const mailboxDirName = "mailboxes"

func sanitizeNodeFile(nodeID string) (string, error) {
	clean := strings.TrimSpace(nodeID)
	if clean == "" {
		return "", errors.New("topologyroute: node_id is required")
	}
	if strings.ContainsAny(clean, `/\:*?"<>|`) || strings.Contains(clean, "..") {
		return "", fmt.Errorf("topologyroute: invalid node_id %q", nodeID)
	}
	return clean + ".jsonl", nil
}

func (s *Store) mailboxPath(nodeID string) (string, error) {
	name, err := sanitizeNodeFile(nodeID)
	if err != nil {
		return "", err
	}
	return filepath.Join(s.baseDir(), mailboxDirName, name), nil
}

// AppendMailbox 将轻量 NotificationEnvelope 追加写入目标节点的独立收件箱（JSONL，
// 与用户排队队列彻底隔离），经有界 filelock.WithPathContext 保护。
func (s *Store) AppendMailbox(ctx context.Context, targetNodeID string, env dto.NotificationEnvelope) error {
	if s.dataRoot == "" {
		return errors.New("topologyroute: dataRoot is empty")
	}
	path, err := s.mailboxPath(targetNodeID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("topologyroute: mkdir mailbox: %w", err)
	}
	env.Summary = dto.TruncateNotificationSummary(env.Summary)
	line, err := json.Marshal(env)
	if err != nil {
		return fmt.Errorf("topologyroute: encode mailbox envelope: %w", err)
	}
	line = append(line, '\n')

	lctx, cancel := s.lockCtx(ctx)
	defer cancel()
	return filelock.WithPathContext(lctx, path+lockSuffix, func() error {
		f, openErr := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if openErr != nil {
			return fmt.Errorf("topologyroute: open mailbox: %w", openErr)
		}
		_, writeErr := f.Write(line)
		closeErr := f.Close()
		if writeErr != nil {
			return fmt.Errorf("topologyroute: append mailbox: %w", writeErr)
		}
		return closeErr
	})
}

// ListMailbox 读取指定节点收件箱中的通知信封（limit <= 0 返回全部，否则返回最新 limit 条）。
func (s *Store) ListMailbox(ctx context.Context, targetNodeID string, limit int) ([]dto.NotificationEnvelope, error) {
	if s.dataRoot == "" {
		return nil, errors.New("topologyroute: dataRoot is empty")
	}
	path, err := s.mailboxPath(targetNodeID)
	if err != nil {
		return nil, err
	}
	lctx, cancel := s.lockCtx(ctx)
	defer cancel()
	var out []dto.NotificationEnvelope
	err = filelock.WithPathContext(lctx, path+lockSuffix, func() error {
		f, openErr := os.Open(path)
		if errors.Is(openErr, os.ErrNotExist) {
			return nil
		}
		if openErr != nil {
			return fmt.Errorf("topologyroute: open mailbox: %w", openErr)
		}
		defer f.Close()
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 0, 16*1024), 512*1024)
		for scanner.Scan() {
			raw := strings.TrimSpace(scanner.Text())
			if raw == "" {
				continue
			}
			var env dto.NotificationEnvelope
			if decErr := json.Unmarshal([]byte(raw), &env); decErr != nil {
				return fmt.Errorf("topologyroute: decode mailbox line: %w", decErr)
			}
			out = append(out, env)
		}
		return scanner.Err()
	})
	if err != nil {
		return nil, err
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}
