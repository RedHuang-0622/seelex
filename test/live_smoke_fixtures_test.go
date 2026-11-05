//go:build manualsmoke || manualsmoke2 || compactlive || computerlive

package test

import (
	"os"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/middle/protocol/model"
)

// copyOpaqueFile 原样复制账号配置到隔离测试目录。内容不解析、不打印；
// 所有真实模型冒烟族共用这一份实现。
func copyOpaqueFile(t *testing.T, source, destination string) {
	t.Helper()
	raw, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("读取账号配置失败: %v", err)
	}
	if err := os.WriteFile(destination, raw, 0o600); err != nil {
		t.Fatalf("写入账号配置副本失败: %v", err)
	}
}

// latestVisibleAssistant 取最后一条有正文、不带工具载荷的 assistant 消息。
func latestVisibleAssistant(conversation []model.Message) string {
	for index := len(conversation) - 1; index >= 0; index-- {
		message := conversation[index]
		if strings.EqualFold(message.Role, "assistant") && message.Tool == nil &&
			strings.TrimSpace(message.Content) != "" {
			return message.Content
		}
	}
	return ""
}
