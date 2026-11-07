package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

func (s *Server) commitSettingsDelta(
	ctx context.Context,
	triggerSessionID string,
	scope dto.SettingsScope,
	scopeID string,
	patch any,
) (dto.SettingsDelta, error) {
	if s == nil || s.settings == nil {
		return dto.SettingsDelta{}, errors.New("settings owner is not assembled")
	}
	raw, err := json.Marshal(patch)
	if err != nil {
		return dto.SettingsDelta{}, fmt.Errorf("encode settings patch: %w", err)
	}
	delta, err := s.settings.Commit(scope, scopeID, raw)
	if err != nil {
		return dto.SettingsDelta{}, err
	}
	// Every active sessiond must advance the global version, otherwise the next
	// delta would look like a gap even when the patch itself was unrelated.
	targets := s.activeHostSessions()
	for _, sessionID := range targets {
		raw, err := s.InvokeHost(ctx, sessionID, apphub.UnitMethodSettingsApply, delta)
		if err == nil {
			var applied dto.SettingsSnapshot
			if decodeErr := json.Unmarshal(raw, &applied); decodeErr == nil &&
				applied.Version == delta.ToVersion {
				continue
			}
			err = fmt.Errorf("settings.apply returned version mismatch")
		}
		if err != nil {
			s.logf("settings.apply 失败：session=%s version=%d scope=%s/%s err=%v（宿主设置快照已落后）",
				sessionID, delta.ToVersion, delta.Scope, delta.ScopeID, err)
			if resyncErr := s.applySettingsSnapshotToHost(ctx, sessionID); resyncErr != nil {
				s.logf("settings.snapshot 恢复失败：session=%s err=%v", sessionID, resyncErr)
			}
		}
	}
	if len(targets) == 0 && strings.TrimSpace(triggerSessionID) != "" {
		s.logf("settings.delta 未投递：session=%s version=%d（宿主不在线）",
			triggerSessionID, delta.ToVersion)
	}
	return delta, nil
}

func (s *Server) applySettingsSnapshotToHost(ctx context.Context, sessionID string) error {
	if s == nil || s.settings == nil {
		return errors.New("settings owner is not assembled")
	}
	snapshot, err := s.settings.Snapshot()
	if err != nil {
		return err
	}
	_, err = s.InvokeHost(ctx, sessionID, apphub.UnitMethodSettingsSnapshot, snapshot)
	return err
}

func (s *Server) activeHostSessions() []string {
	if s == nil {
		return nil
	}
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	out := make([]string, 0, len(s.hosts))
	for sessionID, bindings := range s.hosts {
		if len(bindings) == 0 {
			continue
		}
		out = append(out, sessionID)
	}
	sort.Strings(out)
	return out
}

func (s *Server) projectIDForSession(sessionID string) string {
	if s == nil {
		return ""
	}
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	for _, binding := range s.hosts[strings.TrimSpace(sessionID)] {
		if projectID := strings.TrimSpace(binding.projectID); projectID != "" {
			return projectID
		}
	}
	return ""
}
