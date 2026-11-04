package hubclient

import (
	"context"
	"fmt"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

var (
	_ port.SwitchActions = (*Client)(nil)
	_ port.RoleSettings  = (*Client)(nil)
)

func (c *Client) SetFullAccessFor(ctx context.Context, sessionID string, on bool) (bool, error) {
	result, err := c.policy(ctx, contracthub.MethodPolicyWrite, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpFullAccess, BoolValue: on,
	})
	if err != nil {
		return false, err
	}
	return boolResult(result)
}

func (c *Client) SetPermissionTierFor(ctx context.Context, sessionID, tier string) (string, error) {
	result, err := c.policy(ctx, contracthub.MethodPolicyWrite, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpSetPermissionTier, StringValue: tier,
	})
	return result.StringValue, err
}

func (c *Client) SwitchEffortFor(ctx context.Context, sessionID, level string) error {
	_, err := c.policy(ctx, contracthub.MethodPolicyWrite, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpEffort, StringValue: level,
	})
	return err
}

func (c *Client) SetReasoningEffortFor(ctx context.Context, sessionID, effort string) error {
	_, err := c.policy(ctx, contracthub.MethodPolicyWrite, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpReasoningEffort, StringValue: effort,
	})
	return err
}

func (c *Client) SetLoopLimitFor(ctx context.Context, sessionID string, limit int) error {
	_, err := c.policy(ctx, contracthub.MethodPolicyWrite, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpLoopLimit, IntValue: limit,
	})
	return err
}

func (c *Client) SetSessionReleaseWindowFor(ctx context.Context, sessionID string, window int) (int, error) {
	result, err := c.policy(ctx, contracthub.MethodPolicyWrite, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpSetSessionReleaseWindow, IntValue: window,
	})
	return result.IntValue, err
}

func (c *Client) SessionReleaseWindowFor(ctx context.Context, sessionID string) int {
	result, err := c.policy(ctx, contracthub.MethodPolicyRead, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpSessionReleaseWindow,
	})
	if err != nil {
		return 0
	}
	return result.IntValue
}

func (c *Client) SwitchPluginFor(ctx context.Context, sessionID, name string) error {
	_, err := c.policy(ctx, contracthub.MethodPolicyWrite, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpPlugin, StringValue: name,
	})
	return err
}

func (c *Client) RolePermissionVector(ctx context.Context, sessionID, role string) ([]string, error) {
	result, err := c.policy(ctx, contracthub.MethodPolicyRead, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpRolePermissionVector, Role: role,
	})
	return result.Strings, err
}

func (c *Client) SetRolePermissionVector(ctx context.Context, sessionID, role string, vector []string) error {
	_, err := c.policy(ctx, contracthub.MethodPolicyWrite, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpSetRolePermissionVector, Role: role, Strings: vector,
	})
	return err
}

func (c *Client) RoleDefaultVector(ctx context.Context, sessionID, role string) ([]string, bool, error) {
	result, err := c.policy(ctx, contracthub.MethodPolicyRead, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpRoleDefaultVector, Role: role,
	})
	if err != nil {
		return nil, false, err
	}
	return result.Strings, boolValue(result.Explicit), nil
}

func (c *Client) SetRoleDefaultVector(ctx context.Context, sessionID, role string, vector []string) error {
	_, err := c.policy(ctx, contracthub.MethodPolicyWrite, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpSetRoleDefaultVector, Role: role, Strings: vector,
	})
	return err
}

func (c *Client) RoleAccount(ctx context.Context, sessionID, role string) (string, bool, error) {
	result, err := c.policy(ctx, contracthub.MethodPolicyRead, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpRoleAccount, Role: role,
	})
	return result.Account, boolValue(result.AccountSet), err
}

func (c *Client) SetRoleAccount(ctx context.Context, sessionID, role, account string) error {
	_, err := c.policy(ctx, contracthub.MethodPolicyWrite, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpSetRoleAccount, Role: role, StringValue: account,
	})
	return err
}

func (c *Client) RoleInheritMainAgent(ctx context.Context, sessionID, role string) (bool, error) {
	result, err := c.policy(ctx, contracthub.MethodPolicyRead, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpRoleInheritMainAgent, Role: role,
	})
	if err != nil {
		return false, err
	}
	return boolResult(result)
}

func (c *Client) SetRoleInheritMainAgent(ctx context.Context, sessionID, role string, inherit bool) error {
	_, err := c.policy(ctx, contracthub.MethodPolicyWrite, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpSetRoleInheritMainAgent, Role: role, BoolValue: inherit,
	})
	return err
}

func (c *Client) RoleSSHUserSpaces(ctx context.Context, sessionID, role string) ([]string, error) {
	result, err := c.policy(ctx, contracthub.MethodPolicyRead, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpRoleSSHUserSpaces, Role: role,
	})
	return result.Strings, err
}

func (c *Client) RoleDefaultSSHUserSpaces(ctx context.Context, sessionID, role string) ([]string, error) {
	result, err := c.policy(ctx, contracthub.MethodPolicyRead, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpRoleDefaultSSHUserSpaces, Role: role,
	})
	return result.Strings, err
}

func (c *Client) SetRoleSSHUserSpaces(ctx context.Context, sessionID, role string, paths []string) error {
	_, err := c.policy(ctx, contracthub.MethodPolicyWrite, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpSetRoleSSHUserSpaces, Role: role, Strings: paths,
	})
	return err
}

func (c *Client) SetRoleSessionSSHUserSpaces(ctx context.Context, sessionID, role string, paths []string) error {
	_, err := c.policy(ctx, contracthub.MethodPolicyWrite, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpSetRoleSessionSSHSpaces, Role: role, Strings: paths,
	})
	return err
}

func (c *Client) policy(ctx context.Context, method string, params contracthub.PolicyParams) (contracthub.PolicyResult, error) {
	if err := params.Validate(); err != nil {
		return contracthub.PolicyResult{}, err
	}
	reply, err := c.call(ctx, method, params)
	if err != nil {
		return contracthub.PolicyResult{}, err
	}
	var result contracthub.PolicyResult
	if err := reply.DecodeResult(&result); err != nil {
		return contracthub.PolicyResult{}, fmt.Errorf("%s 回执解码: %w", method, err)
	}
	return result, nil
}

func boolValue(value *bool) bool {
	return value != nil && *value
}

func boolResult(result contracthub.PolicyResult) (bool, error) {
	if result.BoolValue == nil {
		return false, fmt.Errorf("policy 回执缺少 bool_value")
	}
	return *result.BoolValue, nil
}
