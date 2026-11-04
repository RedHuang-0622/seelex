package hubclient

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

var (
	_ port.AccountActions = (*Client)(nil)
	_ port.SessionSSH     = (*Client)(nil)
)

func (c *Client) AccountDetailsFor(ctx context.Context, sessionID, name string) (dto.AccountDetails, error) {
	reply, err := c.call(ctx, contracthub.MethodAccountDetails, contracthub.AccountDetailsParams{SessionID: sessionID, Name: name})
	if err != nil {
		return dto.AccountDetails{}, err
	}
	return decodeResult[dto.AccountDetails](reply, "account.details")
}

func (c *Client) AddAccountFor(ctx context.Context, sessionID string, draft dto.AccountDraft) (dto.AccountAddResult, error) {
	params := contracthub.AccountUpsertParams{SessionID: sessionID, Draft: &draft}
	if err := params.Validate(); err != nil {
		return dto.AccountAddResult{}, err
	}
	reply, err := c.call(ctx, contracthub.MethodAccountUpsert, params)
	if err != nil {
		return dto.AccountAddResult{}, err
	}
	return decodeResult[dto.AccountAddResult](reply, "account.upsert(add)")
}

func (c *Client) UpdateAccountFor(ctx context.Context, sessionID string, update dto.AccountUpdate) (dto.AccountDetails, error) {
	params := contracthub.AccountUpsertParams{SessionID: sessionID, Update: &update}
	if err := params.Validate(); err != nil {
		return dto.AccountDetails{}, err
	}
	reply, err := c.call(ctx, contracthub.MethodAccountUpsert, params)
	if err != nil {
		return dto.AccountDetails{}, err
	}
	return decodeResult[dto.AccountDetails](reply, "account.upsert(update)")
}

func (c *Client) DeleteAccountFor(ctx context.Context, sessionID, name string) (dto.AccountDetails, error) {
	reply, err := c.call(ctx, contracthub.MethodAccountDelete, contracthub.AccountDetailsParams{SessionID: sessionID, Name: name})
	if err != nil {
		return dto.AccountDetails{}, err
	}
	return decodeResult[dto.AccountDetails](reply, "account.delete")
}

func (c *Client) SetAccountWindowFor(ctx context.Context, sessionID, name string, window int) (int, error) {
	reply, err := c.call(ctx, contracthub.MethodAccountWindow, contracthub.AccountWindowParams{
		SessionID: sessionID, Name: name, Window: window,
	})
	if err != nil {
		return 0, err
	}
	return decodeResult[int](reply, "account.window")
}

func (c *Client) State(ctx context.Context, sessionID string) (protocol.SessionSSHInfo, error) {
	reply, err := c.call(ctx, contracthub.MethodSSHUserSpaces, contracthub.AccountRouteParams{SessionID: sessionID})
	if err != nil {
		return protocol.SessionSSHInfo{}, err
	}
	return decodeResult[protocol.SessionSSHInfo](reply, "ssh.user_spaces")
}

func (c *Client) SetAllowed(ctx context.Context, sessionID string, envs []string) (protocol.SessionSSHInfo, error) {
	reply, err := c.call(ctx, contracthub.MethodSSHSet, contracthub.SSHSetParams{
		SessionID: sessionID, Op: contracthub.SSHSetOpAllowed, Envs: envs,
	})
	if err != nil {
		return protocol.SessionSSHInfo{}, err
	}
	return decodeResult[protocol.SessionSSHInfo](reply, "ssh.set(allowed)")
}

func (c *Client) SetEnv(ctx context.Context, sessionID, projectID, env string) (protocol.SessionSSHInfo, error) {
	reply, err := c.call(ctx, contracthub.MethodSSHSet, contracthub.SSHSetParams{
		SessionID: sessionID, ProjectID: projectID, Op: contracthub.SSHSetOpEnv, Env: env,
	})
	if err != nil {
		return protocol.SessionSSHInfo{}, err
	}
	return decodeResult[protocol.SessionSSHInfo](reply, "ssh.set(env)")
}
