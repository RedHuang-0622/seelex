package hub

import (
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

type AccountDetailsParams struct {
	SessionID string `json:"session_id"`
	Name      string `json:"name"`
}

type AccountUpsertParams struct {
	SessionID string             `json:"session_id"`
	Draft     *dto.AccountDraft  `json:"draft,omitempty"`
	Update    *dto.AccountUpdate `json:"update,omitempty"`
}

func (p AccountUpsertParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: account.upsert requires session_id")
	}
	if (p.Draft == nil) == (p.Update == nil) {
		return fmt.Errorf("hub: account.upsert requires exactly one of draft or update")
	}
	return nil
}

type AccountWindowParams struct {
	SessionID string `json:"session_id"`
	Name      string `json:"name"`
	Window    int    `json:"window"`
}

type SSHSetParams struct {
	SessionID string   `json:"session_id"`
	ProjectID string   `json:"project_id,omitempty"`
	Op        string   `json:"op"`
	Env       string   `json:"env,omitempty"`
	Envs      []string `json:"envs,omitempty"`
}

const (
	SSHSetOpAllowed = "allowed"
	SSHSetOpEnv     = "env"
)

func (p SSHSetParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: ssh.set requires session_id")
	}
	switch p.Op {
	case SSHSetOpAllowed, SSHSetOpEnv:
		return nil
	default:
		return fmt.Errorf("hub: unknown ssh.set op %q", p.Op)
	}
}

type SSHUserSpacesResult = protocol.SessionSSHInfo
