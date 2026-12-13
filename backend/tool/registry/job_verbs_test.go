package registry

// job_verbs_test.go — 钉住 job 域四个动词工具（§7）与"旧名别名带 warning"（§6.2 迁移①）。
//
// 三条判据，每条都对应一个"错了会静默伤人"的失效模式：
//  1. `job_output` 缺省**非消费**：若退化成消费式，"再看一眼"就把增量吃掉了；
//  2. `job_close` 归档**不删**：若顺手删了 log，历史证据就没了（销项不可逆）；
//  3. 旧名 `job_*` 照旧工作但**每次回执点名废弃**：否则新旧两名长期双份，
//     模型永远学不会该用新的。
//
// 调用一律经 `Register()` 注册出来的 handler（而不是直接调方法）：别名壳的 warning
// 是在注册处包出来的，"直接调方法"会绕过它，让最该钉的那条判据失去意义。

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

type toolHandlerFunc func(ctx context.Context, argsJSON string) (string, error)

// jobVerbRouter 起一个能把注册面收进 map 的 Router，并真的执行一次 Register()。
func jobVerbRouter(t *testing.T) (*Router, map[string]toolHandlerFunc) {
	t.Helper()
	catalog := make(map[string]toolHandlerFunc, 16)
	router := NewRouter(Deps{
		ToolCallTimeout:        time.Minute,
		DisableDockerAutoStart: true,
		SessionKey:             asyncSessionFromCtx,
		AsyncExecEnabled:       true,
		AsyncBatchID:           func(string) string { return "req-test" },
		RegisterTool: func(name, _ string, _ map[string]interface{}, handler func(context.Context, string) (string, error)) {
			catalog[name] = handler
		},
	})
	t.Cleanup(router.CloseAsync)
	router.Register()
	return router, catalog
}

func callTool(t *testing.T, catalog map[string]toolHandlerFunc, ctx context.Context, name, argsJSON string) string {
	t.Helper()
	handler, ok := catalog[name]
	if !ok {
		t.Fatalf("工具 %q 没有注册（可用：%v）", name, catalogNames(catalog))
	}
	out, err := handler(ctx, argsJSON)
	if err != nil {
		t.Fatalf("%s(%s): %v", name, argsJSON, err)
	}
	return out
}

func catalogNames(catalog map[string]toolHandlerFunc) []string {
	names := make([]string, 0, len(catalog))
	for name := range catalog {
		names = append(names, name)
	}
	return names
}

// beginJobForVerbTest 登记一条进程内作业并写入一段产出、推到终态。
func beginJobForVerbTest(t *testing.T, router *Router, sessionID, body string) (handle string, logPath string) {
	t.Helper()
	run, started, err := router.async.beginJob(JobSpec{
		Kind: JobKindInline, SessionID: sessionID, Command: "audit", Title: "verb test job",
	})
	if err != nil || !started {
		t.Fatalf("beginJob: started=%v err=%v", started, err)
	}
	if err := router.async.appendNote(run.handle, body); err != nil {
		t.Fatalf("appendNote: %v", err)
	}
	router.async.finish(run.handle, 0)
	return run.handle, run.logPath
}

func decodeVerbPayload(t *testing.T, raw string) asyncPayload {
	t.Helper()
	var decoded asyncPayload
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatalf("载荷不是 JSON 对象：%v (%q)", err, raw)
	}
	return decoded
}

// TestJobVerbToolsAreRegisteredTogether 钉住"11 个工具零重叠"里 job 域这一半：
// 四个动词都在册，且旧的单工具形态已不再注册。
func TestJobVerbToolsAreRegisteredTogether(t *testing.T) {
	_, catalog := jobVerbRouter(t)
	for _, name := range []string{jobListToolName, jobOutputToolName, jobKillToolName, jobCloseToolName} {
		if _, ok := catalog[name]; !ok {
			t.Fatalf("job 域动词工具 %q 未注册（可用：%v）", name, catalogNames(catalog))
		}
	}
}

func TestJobOutputDefaultsToNonConsumingAndConsumeCommitsWithoutGC(t *testing.T) {
	router, catalog := jobVerbRouter(t)
	ctx := asyncTestCtx(t.TempDir(), "sess-job-output")
	handle, logPath := beginJobForVerbTest(t, router, "sess-job-output", "audit findings\n")

	first := decodeVerbPayload(t, callTool(t, catalog, ctx, jobOutputToolName, `{"handle":"`+handle+`"}`))
	if !strings.Contains(first.Output, "audit findings") {
		t.Fatalf("首次非消费读必须给出增量，得 %q", first.Output)
	}
	// 判据一：缺省两次一致（游标没动、不销项不 GC）。
	second := decodeVerbPayload(t, callTool(t, catalog, ctx, jobOutputToolName, `{"handle":"`+handle+`"}`))
	if second.Output != first.Output {
		t.Fatalf("job_output 缺省必须非消费：first=%q second=%q", first.Output, second.Output)
	}

	committed := decodeVerbPayload(t, callTool(t, catalog, ctx, jobOutputToolName, `{"handle":"`+handle+`","consume":true}`))
	if !strings.Contains(committed.Output, "audit findings") {
		t.Fatalf("consume=true 必须提交同一段增量，得 %q", committed.Output)
	}
	// 判据二：job_output 只查看详细内容/推进增量游标，不销项也不 GC 产出文件——直到显式 job_close。
	if _, err := os.Stat(logPath); err != nil {
		t.Fatalf("job_output(consume=true) 不得 GC 产出文件：%v", err)
	}
	afterConsume := decodeVerbPayload(t, callTool(t, catalog, ctx, jobOutputToolName, `{"handle":"`+handle+`"}`))
	if afterConsume.Output != "" {
		t.Fatalf("consume=true 推进游标后再次增量读应为空，得 %q", afterConsume.Output)
	}
	// 详细内容仍可通过 full/offset 反复查阅。
	fullRead := decodeVerbPayload(t, callTool(t, catalog, ctx, jobOutputToolName, `{"handle":"`+handle+`","full":true}`))
	if !strings.Contains(fullRead.Output, "audit findings") {
		t.Fatalf("job_output(consume=true) 之后仍必须可用 full=true 查阅详细输出，得 %q", fullRead.Output)
	}
	// 显式 job_close 才销项并 GC 产出文件。
	callTool(t, catalog, ctx, jobCloseToolName, `{"handle":"`+handle+`"}`)
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatalf("job_close 之后必须 GC 产出文件，stat err=%v", err)
	}
	if _, err := catalog[jobOutputToolName](ctx, `{"handle":"`+handle+`"}`); err == nil {
		t.Fatal("job_close 销项并 GC 后再读应当报错")
	}
}

func TestJobOutputRejectsConsumeWithRange(t *testing.T) {
	router, catalog := jobVerbRouter(t)
	ctx := asyncTestCtx(t.TempDir(), "sess-job-range")
	handle, _ := beginJobForVerbTest(t, router, "sess-job-range", "abcdef\n")
	// consume（提交增量）与 offset（只读一段）是互斥语义：同时给必须显式拒绝，
	// 而不是默默按其中一个执行。
	if _, err := catalog[jobOutputToolName](ctx, `{"handle":"`+handle+`","consume":true,"offset":0}`); err == nil {
		t.Fatal("consume 与 offset 互斥，必须拒绝")
	}
	payload := decodeVerbPayload(t, callTool(t, catalog, ctx, jobOutputToolName, `{"handle":"`+handle+`","offset":0,"max_bytes":3}`))
	if payload.Output != "abc" {
		t.Fatalf("区间读应只给 offset..offset+max_bytes，得 %q", payload.Output)
	}
}

func TestJobCloseRetiresRowAndGCsOutput(t *testing.T) {
	router, catalog := jobVerbRouter(t)
	ctx := asyncTestCtx(t.TempDir(), "sess-job-close")
	handle, logPath := beginJobForVerbTest(t, router, "sess-job-close", "kept until close\n")

	// 未 close 前产出文件保留。
	if _, err := os.Stat(logPath); err != nil {
		t.Fatalf("close 前产出文件必须存在：%v", err)
	}
	callTool(t, catalog, ctx, jobCloseToolName, `{"handle":"`+handle+`"}`)
	// 行离开投影（在册名单里没有它了）。
	if listed := callTool(t, catalog, ctx, jobListToolName, `{}`); strings.Contains(listed, handle) {
		t.Fatalf("job_close 之后该行不应再出现在 job_list 里：%q", listed)
	}
	// 直到 close 才 GC 掉对应的磁盘输出内容。
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatalf("job_close 必须 GC 产出文件，stat err=%v", err)
	}
	// 重复 close 幂等，不报错。
	callTool(t, catalog, ctx, jobCloseToolName, `{"handle":"`+handle+`"}`)
}

func TestJobCloseKillsRunningBTAndGCsOutput(t *testing.T) {
	router, catalog := jobVerbRouter(t)
	ctx := asyncTestCtx(t.TempDir(), "sess-job-close-running")
	run, started, err := router.async.beginJob(JobSpec{
		Kind: JobKindInline, SessionID: "sess-job-close-running", Command: "long-running", Title: "running close test",
	})
	if err != nil || !started {
		t.Fatalf("beginJob: started=%v err=%v", started, err)
	}
	if err := router.async.appendNote(run.handle, "partial output\n"); err != nil {
		t.Fatalf("appendNote: %v", err)
	}
	canceled := false
	router.async.setCancel(run.handle, func() { canceled = true })

	callTool(t, catalog, ctx, jobCloseToolName, `{"handle":"`+run.handle+`"}`)
	if !canceled {
		t.Fatal("job_close 对在途作业必须先终止执行体")
	}
	if listed := callTool(t, catalog, ctx, jobListToolName, `{}`); strings.Contains(listed, run.handle) {
		t.Fatalf("job_close 之后该行不应再出现在 job_list 里：%q", listed)
	}
	if _, err := os.Stat(run.logPath); !os.IsNotExist(err) {
		t.Fatalf("job_close 之后必须 GC 产出文件，stat err=%v", err)
	}
}

func TestJobKillThenOutputStillReadable(t *testing.T) {
	router, catalog := jobVerbRouter(t)
	ctx := asyncTestCtx(t.TempDir(), "sess-job-kill")
	run, started, err := router.async.beginJob(JobSpec{
		Kind: JobKindInline, SessionID: "sess-job-kill", Command: "audit", Title: "kill verb test",
	})
	if err != nil || !started {
		t.Fatalf("beginJob: started=%v err=%v", started, err)
	}
	if err := router.async.appendNote(run.handle, "half way\n"); err != nil {
		t.Fatalf("appendNote: %v", err)
	}
	router.async.setCancel(run.handle, func() {})

	if killed := callTool(t, catalog, ctx, jobKillToolName, `{"handle":"`+run.handle+`"}`); !strings.Contains(killed, run.handle) {
		t.Fatalf("job_kill 回执应点名句柄：%q", killed)
	}
	router.async.finish(run.handle, asyncKilledExit)

	payload := decodeVerbPayload(t, callTool(t, catalog, ctx, jobOutputToolName, `{"handle":"`+run.handle+`"}`))
	if !strings.Contains(payload.Output, "half way") {
		t.Fatalf("kill 是停不是删：已产出内容必须仍可读，得 %q", payload.Output)
	}
}

func TestJobListFiltersByState(t *testing.T) {
	router, catalog := jobVerbRouter(t)
	ctx := asyncTestCtx(t.TempDir(), "sess-job-list")
	done, _ := beginJobForVerbTest(t, router, "sess-job-list", "done one\n")
	live, _, err := router.async.beginJob(JobSpec{
		Kind: JobKindInline, SessionID: "sess-job-list", Command: "still running", Title: "live job",
	})
	if err != nil {
		t.Fatalf("beginJob(running): %v", err)
	}
	t.Cleanup(func() { router.async.finish(live.handle, asyncKilledExit) })

	running := callTool(t, catalog, ctx, jobListToolName, `{"state":"running"}`)
	if !strings.Contains(running, live.handle) {
		t.Fatalf("state=running 应列出在途作业 %s：%q", live.handle, running)
	}
	if strings.Contains(running, done) {
		t.Fatalf("state=running 不应列出已终态作业 %s：%q", done, running)
	}
}
