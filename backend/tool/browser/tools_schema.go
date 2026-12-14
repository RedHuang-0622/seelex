package browser

import "context"

type toolSpec struct {
	name        string
	description string
	schema      map[string]any
	handler     func(context.Context, string) (string, error)
}

func objSchema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func toolSpecs(t *Tools) []toolSpec {
	return []toolSpec{
		{
			name:        ToolOpen,
			description: "启动或复用独立后台持久化浏览器并打开标签页，不抢占用户桌面键鼠。",
			schema: objSchema(map[string]any{
				"url":    map[string]any{"type": "string", "description": "可选：打开后立即导航的 URL"},
				"tab_id": map[string]any{"type": "string", "description": "可选：复用已有标签页 ID"},
			}),
			handler: t.handleOpen,
		},
		{
			name:        ToolTabs,
			description: "列出、切换或关闭受控浏览器标签页。",
			schema: objSchema(map[string]any{
				"action": map[string]any{"type": "string", "enum": []string{"list", "switch", "close"}},
				"tab_id": map[string]any{"type": "string"},
			}, "action"),
			handler: t.handleTabs,
		},
		{
			name:        ToolNavigate,
			description: "在受控浏览器标签页中导航到指定 URL。",
			schema: objSchema(map[string]any{
				"url":    map[string]any{"type": "string"},
				"tab_id": map[string]any{"type": "string"},
			}, "url"),
			handler: t.handleNavigate,
		},
		{
			name:        ToolSnapshot,
			description: "提取页面 Accessibility Tree（带可交互元素引用 ref），可选附带页面截图送入视觉上下文。",
			schema: objSchema(map[string]any{
				"tab_id":           map[string]any{"type": "string"},
				"with_screenshot":  map[string]any{"type": "boolean"},
				"interactive_only": map[string]any{"type": "boolean"},
			}),
			handler: t.handleSnapshot,
		},
		{
			name:        ToolReadPage,
			description: "提取当前页面结构化正文文本，适合长文章阅读以节省视觉 token。",
			schema: objSchema(map[string]any{
				"tab_id":    map[string]any{"type": "string"},
				"max_chars": map[string]any{"type": "integer"},
			}),
			handler: t.handleReadPage,
		},
		{
			name:        ToolClick,
			description: "在受控浏览器中点击元素（优先使用 snapshot 返回的 ref，坐标作为兜底）。",
			schema: objSchema(map[string]any{
				"tab_id": map[string]any{"type": "string"},
				"ref":    map[string]any{"type": "string"},
				"x":      map[string]any{"type": "number"},
				"y":      map[string]any{"type": "number"},
				"button": map[string]any{"type": "string", "enum": []string{"left", "right", "middle"}},
				"double": map[string]any{"type": "boolean"},
			}),
			handler: t.handleClick,
		},
		{
			name:        ToolType,
			description: "向当前焦点或指定 ref 元素输入文本，可选清空原值并提交。",
			schema: objSchema(map[string]any{
				"tab_id": map[string]any{"type": "string"},
				"ref":    map[string]any{"type": "string"},
				"text":   map[string]any{"type": "string"},
				"clear":  map[string]any{"type": "boolean"},
				"submit": map[string]any{"type": "boolean"},
			}, "text"),
			handler: t.handleType,
		},
		{
			name:        ToolPress,
			description: "向受控浏览器发送按键（如 Enter、Escape、Tab）。",
			schema: objSchema(map[string]any{
				"tab_id": map[string]any{"type": "string"},
				"key":    map[string]any{"type": "string"},
			}, "key"),
			handler: t.handlePress,
		},
		{
			name:        ToolScroll,
			description: "在受控浏览器页面中按方向滚动。",
			schema: objSchema(map[string]any{
				"tab_id":    map[string]any{"type": "string"},
				"direction": map[string]any{"type": "string", "enum": []string{"up", "down", "left", "right"}},
				"amount":    map[string]any{"type": "number"},
			}),
			handler: t.handleScroll,
		},
		{
			name:        ToolWait,
			description: "等待指定毫秒数以便页面异步渲染完成。",
			schema: objSchema(map[string]any{
				"tab_id": map[string]any{"type": "string"},
				"ms":     map[string]any{"type": "integer"},
			}),
			handler: t.handleWait,
		},
		{
			name:        ToolHandoff,
			description: "遇到登录、扫码、支付或人机验证（CAPTCHA）时暂停并请求人工接管，待用户完成后继续。",
			schema: objSchema(map[string]any{
				"tab_id": map[string]any{"type": "string"},
				"reason": map[string]any{"type": "string"},
			}, "reason"),
			handler: t.handleHandoff,
		},
	}
}
