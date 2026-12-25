package consolidate

import "regexp"

type secretRule struct {
	name    string
	pattern *regexp.Regexp
}

var secretRules = []secretRule{
	{name: "openai_or_anthropic_key", pattern: regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}\b`)},
	{name: "github_pat", pattern: regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}\b`)},
	{name: "github_fine_grained_pat", pattern: regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}\b`)},
	{name: "google_api_key", pattern: regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{20,}\b`)},
	{name: "aws_access_key", pattern: regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
	{name: "private_key_block", pattern: regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)},
	{name: "bearer_token", pattern: regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._-]{20,}`)},
	{name: "dsn_credentials", pattern: regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^:\s/@]+:[^@\s]+@[^\s]+`)},
}

// ContainsSecret 确定性扫描文本中的常见凭证、私钥或带密码 DSN。
// 命中即返回 (true, ruleName)，由归并裁决器硬拒绝入库。
func ContainsSecret(text string) (bool, string) {
	if text == "" {
		return false, ""
	}
	for _, rule := range secretRules {
		if rule.pattern.MatchString(text) {
			return true, rule.name
		}
	}
	return false, ""
}
