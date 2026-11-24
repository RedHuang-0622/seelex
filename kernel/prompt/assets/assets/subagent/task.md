# Subagent Task
- 节点 ID: {{.NodeID}}
- 执行预算：最大迭代轮数 {{.MaxLoops}}，最大输出 tokens {{.MaxOutputTokens}}
- 收尾提交前缀：seelex/{{.NodeID}}
{{if .Evidence}}- 项目背景（父代理证据）:
{{.Evidence}}
{{end}}
目标：
- {{.Goal}}
