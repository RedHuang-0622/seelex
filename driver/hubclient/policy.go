package hubclient

import (
	"context"
	"fmt"

	"github.com/RedHuang-0622/seelex/contract/dto"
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

func (c *Client) SetPermissionProfileFor(ctx context.Context, sessionID, profile string) (string, error) {
	result, err := c.policy(ctx, contracthub.MethodPolicyWrite, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpSetPermissionProfile, StringValue: profile,
	})
	return result.StringValue, err
}

// SetAllowDesktopFor 按会话切「允许操作电脑」收窄开关；回执缺 bool 时显式报错
// （不把"没回执"当成"关掉了"）。
func (c *Client) SetAllowDesktopFor(ctx context.Context, sessionID string, on bool) (bool, error) {
	result, err := c.policy(ctx, contracthub.MethodPolicyWrite, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpSetAllowDesktop, BoolValue: on,
	})
	if err != nil {
		return false, err
	}
	return boolResult(result)
}

// SetAllowNetFor 按会话切「允许联网」开关；回执缺 bool 时显式报错（不把"没回执"
// 当成"关掉了"）。
func (c *Client) SetAllowNetFor(ctx context.Context, sessionID string, on bool) (bool, error) {
	result, err := c.policy(ctx, contracthub.MethodPolicyWrite, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpSetAllowNet, BoolValue: on,
	})
	if err != nil {
		return false, err
	}
	return boolResult(result)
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

func (c *Client) ReloadPluginsFor(ctx context.Context, sessionID string) error {
	_, err := c.policy(ctx, contracthub.MethodPolicyWrite, contracthub.PolicyParams{
		SessionID: sessionID, Op: contracthub.PolicyOpPluginsReload,
	})
	return err
}

func (c *Client) ReadPluginDocumentFor(ctx context.Context, sessionID, pluginName, kind, skillName string) (dto.PluginDocument, error) {
	result, err := c.policy(ctx, contracthub.MethodPolicyRead, contracthub.PolicyParams{
		SessionID: sessionID,
		Op:        contracthub.PolicyOpPluginDocument,
		Plugin:    pluginName,
		DocKind:   kind,
		Skill:     skillName,
	})
	if err != nil {
		return dto.PluginDocument{}, err
	}
	if result.PluginDocument == nil {
		return dto.PluginDocument{}, fmt.Errorf("hub: missing plugin_document in policy response")
	}
	return *result.PluginDocument, nil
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

func (c *Client) policy(ctx context.Context, method string, params contracthub.PolicyParams) (contracthub.PolicyResult, error) {
	if err := params.Validate(); err != nil {
		return contracthub.PolicyResult{}, err
	}
	// policy 的读写都落在**会话宿主**上（会话槽 / 执行门 / 落盘设置），宿主不在时
	// 板子先唤醒再转发。因此按唤醒预算等回执：用缺省 15s 会在唤醒完成前放弃，
	// 用户看到的是一次真实的"权限切换 15s 后失败"，而权限其实正在生效的路上。
	// 预算只影响"等多久"，不改变任何一次切换的耗时。
	reply, err := c.callWithTimeout(ctx, method, params, LifecycleWakeBudget)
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
