package sessiondapp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sessiond_master_test.go —— v26 C-5 的判据：`--spec` 的 dot 段（Dot master 身份）
// 与 role=session 的 master 装配路径。
//
// 判据三面：
//  1. spec 解析：dot 段进 / 出；DisallowUnknownFields 的兼容语义（旧二进制显式拒绝）；
//  2. 装配路径：master wiring 校验（缺 role_name 拒、带 parent/task/lease 拒）；
//  3. 参数面：--role=session + 单体装配旗标仍然显式拒绝（只有 --spec 可进 master）。

func writeSpec(t *testing.T, raw string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "spec.json")
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("写 spec: %v", err)
	}
	return path
}

func TestMasterSpecParsesDotIdentity(t *testing.T) {
	path := writeSpec(t, `{
	  "role_name": "atlas",
	  "plugins": ["atlas"],
	  "system_prompt": "你是 atlas，一个常驻的 Dot master",
	  "execution": {"surface": "hub", "session_id": "s-master"},
	  "dot": {"id": "dot-1", "name": "atlas"}
	}`)
	spec, hash, err := LoadTeammateSpec(path)
	if err != nil {
		t.Fatalf("LoadTeammateSpec: %v", err)
	}
	if spec.Dot.ID != "dot-1" || spec.Dot.Name != "atlas" {
		t.Fatalf("dot 身份没读到：%+v", spec.Dot)
	}
	if spec.RoleName != "atlas" || hash == "" {
		t.Fatalf("装配段没读到：role=%q hash=%q", spec.RoleName, hash)
	}
	wiring := wiringFromSpec(spec)
	wiring.SpecHash = hash
	wiring.FromSpec = true
	if err := validateMasterWiring(&wiring); err != nil {
		t.Fatalf("validateMasterWiring: %v", err)
	}
	if !wiring.IsMaster() {
		t.Fatal("wiring 未识别为 master")
	}
	payload := wiring.firstEventPayload(SessiondRoleSession, "dot")
	if payload["role"] != SessiondRoleSession || payload["member_kind"] != "dot" {
		t.Fatalf("master 首事件身份栏不对：%v", payload)
	}
	dot, ok := payload["dot"].(map[string]any)
	if !ok || dot["id"] != "dot-1" || dot["pinned"] != true {
		t.Fatalf("首事件缺 dot 身份（审计面）：payload=%v", payload["dot"])
	}
	encoded, _ := json.Marshal(payload)
	// 提示词正文不进事件（D21：首事件是事实，不是 spec 副本）。
	if strings.Contains(string(encoded), "常驻的 Dot master") {
		t.Fatalf("首事件不该带提示词正文：%s", encoded)
	}
}

func TestMasterSpecRejectsBadShapes(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"缺 dot 段", `{"role_name":"atlas"}`, "Dot master 形态"},
		{"缺 role_name", `{"dot":{"id":"dot-1","name":"atlas"}}`, "role_name"},
		{"带 parent", `{"role_name":"atlas","dot":{"id":"dot-1"},"execution":{"parent_upid":"upid-x"}}`, "parent_upid"},
		{"带 task", `{"role_name":"atlas","dot":{"id":"dot-1"},"task":{"input":"干活"}}`, "task"},
		{"带 lease", `{"role_name":"atlas","dot":{"id":"dot-1"},"lease":{"upid":"u"}}`, "lease"},
	}
	for _, item := range cases {
		path := writeSpec(t, item.raw)
		if _, _, loadErr := LoadTeammateSpec(path); loadErr == nil {
			// Load 层只管形状；"缺 dot 段 / 段位非法"的语义校验在 resolve 层。
			if _, resolveErr := resolveTeammateWiring(SessiondOptions{
				Version: "test", Role: SessiondRoleSession, SpecPath: path,
			}); resolveErr == nil {
				t.Fatalf("%s：resolve 应拒绝", item.name)
			}
		}
	}
}

// TestMasterWiringValidationGoesThroughResolve 钉住 master 路径的 resolve 入口：
// --role=session + 带 dot 的 spec → wiring 装配成功；validateMasterWiring 的错误
// 在 resolve 里可见。
func TestMasterWiringValidationGoesThroughResolve(t *testing.T) {
	path := writeSpec(t, `{"role_name":"atlas","plugins":["atlas"],"dot":{"id":"dot-1","name":"atlas"}}`)
	opts := SessiondOptions{Version: "test", Role: SessiondRoleSession, Kind: SessiondKindSubagent, SpecPath: path}
	wiring, err := resolveTeammateWiring(opts)
	if err != nil {
		t.Fatalf("resolveTeammateWiring(master)：%v", err)
	}
	if !wiring.IsMaster() || wiring.RoleName != "atlas" {
		t.Fatalf("master wiring 不符：%+v", wiring)
	}
	// 缺 role_name 的 spec 在 resolve 就拒绝（错误文案可见）。
	bad := writeSpec(t, `{"dot":{"id":"dot-1","name":"atlas"}}`)
	if _, err := resolveTeammateWiring(SessiondOptions{Role: SessiondRoleSession, SpecPath: bad}); err == nil {
		t.Fatal("缺 role_name 的 master spec 应被拒绝")
	}
}

func TestNormalizeSessiondStillRejectsSessionWiringFlags(t *testing.T) {
	cases := []struct {
		name string
		opts SessiondOptions
	}{
		{"--plugin", SessiondOptions{Role: SessiondRoleSession, Plugins: []string{"atlas"}}},
		{"--system-prompt", SessiondOptions{Role: SessiondRoleSession, SystemPrompt: "x"}},
		{"--permission-group", SessiondOptions{Role: SessiondRoleSession, PermissionGroups: []string{"rw:r"}}},
		{"--role-name", SessiondOptions{Role: SessiondRoleSession, RoleName: "atlas"}},
		{"--model-policy", SessiondOptions{Role: SessiondRoleSession, ModelPolicy: "fast"}},
		{"--parent-upid", SessiondOptions{Role: SessiondRoleSession, ParentUPID: "upid-x"}},
	}
	for _, item := range cases {
		if _, err := normalizeSessiond(item.opts); err == nil {
			t.Fatalf("%s：--role=session 带装配旗标应被拒绝", item.name)
		}
	}
	// SpecPath 本身现在合法（内容校验在 resolve）——不再被参数面拒绝。
	if _, err := normalizeSessiond(SessiondOptions{Version: "test", Role: SessiondRoleSession, SpecPath: "x.json"}); err != nil {
		t.Fatalf("--role=session + --spec（master 形态候选）不应被参数面拒绝：%v", err)
	}
}

// TestRunSessiondMasterWiringEndToEnd 走 RunSessiond 全链（解析 → 合并 → 规整）：
// master spec 能装配成功，且 SessionID 从 spec 补进 opts。
func TestRunSessiondMasterWiringEndToEnd(t *testing.T) {
	path := writeSpec(t, `{
	  "role_name": "atlas",
	  "plugins": ["atlas"],
	  "dot": {"id": "dot-1", "name": "atlas"},
	  "execution": {"session_id": "s-from-spec"}
	}`)
	app, err := RunSessiond(SessiondOptions{Version: "test", Role: SessiondRoleSession, Kind: SessiondKindSubagent, SpecPath: path})
	if err != nil {
		t.Fatalf("RunSessiond(master)：%v", err)
	}
	if app.wiring.Dot.ID != "dot-1" || app.opts.SessionID != "s-from-spec" {
		t.Fatalf("master 装配不符：dot=%+v session=%q", app.wiring.Dot, app.opts.SessionID)
	}
	if app.opts.RoleName != "" {
		t.Fatalf("master 的 role_name 不应合并进 opts（会误触旗标检查）：%q", app.opts.RoleName)
	}
	if !app.wiring.IsMaster() {
		t.Fatal("装配结果未识别为 master")
	}
}
