package im

import (
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// config.go —— im 驱动的凭据配置（config/im.yaml）。
//
// 凭据纪律（AGENTS.md §4 / plan §6.4 红线 2）：token 只从本文件读，不进日志、
// 不进错误文案、不进示例文件——仓库只提供 `config/im.example.yaml`（全占位）。
// 本文件刻意**不含渠道绑定**：绑定唯一事实源是 dot 注册表（store/dot，经
// dot.list 读），驱动只按 ChannelRef 反查——两份绑定必然漂移。

// Config 是 im.yaml 的形状。
type Config struct {
	Platforms struct {
		Telegram *TelegramConfig `yaml:"telegram" json:"telegram"`
		WeChat   *WeChatConfig   `yaml:"wechat" json:"wechat"`
	} `yaml:"platforms" json:"platforms"`
}

// LoadConfig 读一份 im 驱动配置（path 缺省 = SEELEX_IM_CONFIG 环境变量）。
func LoadConfig(path string) (Config, error) {
	var config Config
	if strings.TrimSpace(path) == "" {
		path = os.Getenv("SEELEX_IM_CONFIG")
	}
	if strings.TrimSpace(path) == "" {
		return config, fmt.Errorf("im: 缺少配置路径（用 -im-config 或 SEELEX_IM_CONFIG 指向 config/im.yaml）")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return config, fmt.Errorf("im: 读配置失败（%s）: %w", path, err)
	}
	if err := yaml.Unmarshal(raw, &config); err != nil {
		return config, fmt.Errorf("im: 配置解析失败（%s）: %w", path, err)
	}
	return config, nil
}

// BuildAdapter 按配置装配首个可用平台适配器（一次驱动只装配一个平台）。
// 同时配置 telegram 与 wechat 时显式报错，不做静默优先级选择。
func BuildAdapter(config Config) (Adapter, error) {
	telegram := config.Platforms.Telegram
	wechat := config.Platforms.WeChat
	switch {
	case telegram != nil && wechat != nil:
		return nil, fmt.Errorf("im: 同时配置了 platforms.telegram 与 platforms.wechat；一次驱动只装配一个平台，请只保留一个平台配置")
	case telegram != nil:
		return NewTelegramAdapter(*telegram)
	case wechat != nil:
		return NewWechatAdapter(*wechat)
	default:
		return nil, fmt.Errorf("im: 配置里没有可用平台（支持 platforms.telegram / platforms.wechat；渠道绑定在 dot 注册表，不在这里）")
	}
}
