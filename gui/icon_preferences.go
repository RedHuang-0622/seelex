package gui

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// 图标客制化偏好（图标集 + 逐项覆盖）的宿主读写面。
//
// 落点：偏好文件与外观设置同目录（用户数据根），用户自定义 SVG 放在它旁边的 `icons/`。
// clean / release 链不触碰这个目录，因此用户自定义图标是**用户数据**，不会被覆盖或删除。
//
// 读宽容、写严格：读路径遇到未知图标集 / 畸形规格 / 损坏文件一律回落内置默认并出声一行
// （不能让一份坏设置挡住启动）；写路径遇到同样的输入**显式失败且不落盘**
// （不能让坏值被静默写进盘）。

const (
	// iconCustomDirName 是用户自定义 SVG 的目录名（相对偏好文件所在目录）。
	iconCustomDirName = "icons"
	// iconCustomMaxBytes 是单个自定义 SVG 的体积上限：图标是几 KB 的矢量，
	// 64 KiB 足够宽松，又能挡住"把整张位图塞进 .svg"的误用。
	iconCustomMaxBytes = 64 * 1024
)

// iconPreferencesFile 是落盘正文（自解释 JSON）。
type iconPreferencesFile struct {
	Set       string            `json:"set"`
	Overrides map[string]string `json:"overrides,omitempty"`
}

// iconEventAttrPattern 匹配 SVG 里的事件属性（onload= / onclick= …）。
var iconEventAttrPattern = regexp.MustCompile(`(?i)\son[a-z]+\s*=`)

// iconHrefPattern 匹配任何 href / xlink:href（外链与脚本伪协议都走它）。
var iconHrefPattern = regexp.MustCompile(`(?i)\b(xlink:)?href\s*=`)

// readIconPreferences 读图标偏好并解析成读面。文件不存在 / 损坏 / 含未知词一律回落
// 内置默认并出声，**永不报错**——图标偏好不该阻断启动。
func readIconPreferences(path string) (protocol.IconPreferences, error) {
	fallback := protocol.IconPreferences{Set: protocol.IconSetBuiltIn}
	if strings.TrimSpace(path) == "" {
		return fallback, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("icon: 读取图标偏好失败（回落内置默认）: %v", err)
		}
		return fallback, nil
	}
	var parsed iconPreferencesFile
	if err := json.Unmarshal(raw, &parsed); err != nil {
		log.Printf("icon: 图标偏好文件损坏（回落内置默认）: %v", err)
		return fallback, nil
	}
	set, err := protocol.NormalizeIconSet(parsed.Set)
	if err != nil {
		log.Printf("icon: %v（回落内置默认）", err)
		set = protocol.IconSetBuiltIn
	}
	overrides := map[string]string{}
	for slot, spec := range parsed.Overrides {
		if _, _, err := protocol.ParseIconOverrideSpec(spec); err != nil {
			log.Printf("icon: 忽略无效的图标覆盖 %q=%q：%v", slot, spec, err)
			continue
		}
		overrides[slot] = spec
	}
	return resolveIconPreferences(path, set, overrides), nil
}

// writeIconPreferences 落盘图标偏好。路径为空 = 宿主不落盘（浏览器预览 / 未接线），
// 写是 no-op 且不算失败。
func writeIconPreferences(path string, set string, overrides map[string]string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	payload, err := json.MarshalIndent(iconPreferencesFile{Set: set, Overrides: overrides}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(payload, '\n'), 0o644)
}

// resolveIconPreferences 把"图标集 + 原始覆盖规格"解析成读面：非 custom 覆盖恒为 ok，
// custom 覆盖按用户数据根里的文件实况给出 ok / missing / invalid，并在降级时出声。
func resolveIconPreferences(path string, set string, overrides map[string]string) protocol.IconPreferences {
	resolved := protocol.IconPreferences{Set: set}
	if len(overrides) == 0 {
		return resolved
	}
	resolved.Overrides = make(map[string]protocol.IconOverride, len(overrides))
	for slot, spec := range overrides {
		source, name, err := protocol.ParseIconOverrideSpec(spec)
		if err != nil {
			note := fmt.Sprintf("图标覆盖规格无效：%v", err)
			log.Printf("icon: 槽位 %q %s（回落内置默认）", slot, note)
			resolved.Overrides[slot] = protocol.IconOverride{
				Spec:   spec,
				Status: protocol.IconOverrideStatusInvalid,
				Note:   note,
			}
			continue
		}
		override := protocol.IconOverride{Spec: spec, Status: protocol.IconOverrideStatusOK}
		if source == protocol.IconOverrideSourceCustom {
			svg, status, note := readCustomIconSVG(path, name)
			override.Status = status
			override.Note = note
			override.SVG = svg
			if status != protocol.IconOverrideStatusOK {
				log.Printf("icon: 槽位 %q %s（回落内置默认）", slot, note)
			}
		}
		resolved.Overrides[slot] = override
	}
	return resolved
}

// readCustomIconSVG 从用户数据根读一枚自定义 SVG 并做安全校验。
// 返回 (正文, 状态, 说明)：缺失 → missing；不是安全 SVG → invalid；否则 ok。
func readCustomIconSVG(preferencesPath string, slug string) (string, string, string) {
	if strings.TrimSpace(preferencesPath) == "" {
		return "", protocol.IconOverrideStatusMissing,
			"宿主未提供图标偏好落盘路径，自定义图标不可用"
	}
	dir := filepath.Join(filepath.Dir(preferencesPath), iconCustomDirName)
	file := filepath.Join(dir, slug+".svg")
	// 词法层已经拒绝了 `..` 与分隔符，这里再钉一次：解析后的路径必须仍落在 icons/ 内。
	if cleaned := filepath.Clean(file); !strings.HasPrefix(cleaned, filepath.Clean(dir)+string(os.PathSeparator)) {
		return "", protocol.IconOverrideStatusInvalid,
			fmt.Sprintf("自定义图标路径逃出 icons 目录: %s.svg", slug)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		if os.IsNotExist(err) {
			return "", protocol.IconOverrideStatusMissing,
				fmt.Sprintf("自定义图标不存在: %s.svg", slug)
		}
		return "", protocol.IconOverrideStatusMissing,
			fmt.Sprintf("自定义图标读不到: %s.svg（%v）", slug, err)
	}
	if len(data) > iconCustomMaxBytes {
		return "", protocol.IconOverrideStatusInvalid,
			fmt.Sprintf("自定义图标超过体积上限（%d 字节）: %s.svg", iconCustomMaxBytes, slug)
	}
	if !safeInlineSVG(data) {
		return "", protocol.IconOverrideStatusInvalid,
			fmt.Sprintf("自定义图标不是安全 SVG: %s.svg", slug)
	}
	return string(data), protocol.IconOverrideStatusOK, ""
}

// safeInlineSVG 判定一段正文能不能安全地内联进界面。
//
// 判据是**结构要求 + 拒绝清单**：必须是单个根 <svg>、必须带 viewBox；脚本、事件属性、
// 任何 href、外链、foreignObject、image、use、style、实体声明一律拒绝。
// 前端把它塞进 innerHTML，脚本标签本身不会执行，但事件属性与外链仍可被利用。
func safeInlineSVG(data []byte) bool {
	text := strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
	if !strings.HasPrefix(text, "<svg") {
		return false
	}
	lower := strings.ToLower(text)
	if !strings.HasSuffix(lower, "</svg>") {
		return false
	}
	if !strings.Contains(lower, "viewbox") {
		return false
	}
	for _, banned := range []string{
		"<script", "<foreignobject", "<image", "<use", "<style",
		"<!entity", "<!doctype", "javascript:", "data:text/html",
	} {
		if strings.Contains(lower, banned) {
			return false
		}
	}
	if iconEventAttrPattern.MatchString(text) || iconHrefPattern.MatchString(text) {
		return false
	}
	// 允许 SVG / XLink 命名空间声明，其余任何外链都不许（默认必须离线可用）。
	stripped := strings.ReplaceAll(lower, "http://www.w3.org/2000/svg", "")
	stripped = strings.ReplaceAll(stripped, "http://www.w3.org/1999/xlink", "")
	if strings.Contains(stripped, "http://") || strings.Contains(stripped, "https://") || strings.Contains(stripped, "url(") {
		return false
	}
	return true
}
