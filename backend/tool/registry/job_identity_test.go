package registry

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// 作业身份层的判据（2026-10-15 审计 D1）：**句柄自带来源** + **未知句柄显式报错**。
//
// 缺陷本体（真实会话证据见 docs/2026-10-15-teamwork-defect-audit/README.md）：两张作业表
// 各自维护派发序号却共用同一套句柄形状（都从 `a1` 起），于是同一个会话里能同时存在两条
// `a5`；把其中一条交给另一张表的管理工具会**静默命中无关作业**。命名空间 token 防住了
// 静默命中；plan §4.8 之后 job_* 统一管理同一张表里的子代理作业，不再有跨表拒绝判据。

// TestJobHandlesCarryTheirTableToken：三类后台作业各自铸造的句柄必须带自己的 token。
func TestJobHandlesCarryTheirTableToken(t *testing.T) {
	router := asyncTestRouter(t, true)
	ctx := asyncTestCtx(t.TempDir(), "sess-ns")

	t.Run("process", func(t *testing.T) {
		payload := dispatchForTest(t, router, ctx, "echo ns")
		assertNamespace(t, payload.Handle, dto.JobNamespaceToolJob)
	})

	t.Run("inline", func(t *testing.T) {
		args, err := json.Marshal(map[string]interface{}{"paths": []string{"a.go", "b.go"}})
		if err != nil {
			t.Fatal(err)
		}
		output, err := router.scopedReadBatch(ctx, string(args))
		if err != nil {
			t.Fatalf("read_batch: %v", err)
		}
		var receipt struct {
			Jobs []struct {
				Handle string `json:"handle"`
			} `json:"jobs"`
		}
		if err := json.Unmarshal([]byte(output), &receipt); err != nil {
			t.Fatalf("解析回执: %v (%q)", err, output)
		}
		if len(receipt.Jobs) != 2 {
			t.Fatalf("回执条数 = %d，want 2", len(receipt.Jobs))
		}
		for _, job := range receipt.Jobs {
			assertNamespace(t, job.Handle, dto.JobNamespaceToolJob)
		}
	})

	t.Run("subagent", func(t *testing.T) {
		handle, err := router.AddSubagentJob(JobSpec{
			SessionID: "sess-ns", Title: "子代理作业", Command: "probe",
		}, nil)
		if err != nil {
			t.Fatalf("AddSubagentJob: %v", err)
		}
		assertNamespace(t, handle, dto.JobNamespaceSubagent)
	})
}

// TestBgManageErrorsOnUnknownHandles：未知句柄必须在工具边界报错——不再有"跨表一律
// 拒绝"的判据（plan §4.8），但"找不到这条作业"仍要响亮失败，不得静默成功。
func TestBgManageErrorsOnUnknownHandles(t *testing.T) {
	router := asyncTestRouter(t, true)
	ctx := asyncTestCtx(t.TempDir(), "sess-ns")
	own := dispatchForTest(t, router, ctx, "echo ns").Handle

	cases := []struct {
		name   string
		handle string
	}{
		{"未登记的子代理句柄", dto.JobHandle(dto.JobNamespaceSubagent, 3)},
		{"未登记的团队句柄", dto.JobHandle(dto.JobNamespaceTeamwork, 7)},
		{"旧形态（无 token）", "a5"},
		{"外来字符串", "handle-from-nowhere"},
	}
	for _, testCase := range cases {
		for _, op := range []string{"observe", "fetch", "kill", "done"} {
			args, err := json.Marshal(map[string]interface{}{"op": op, "handle": testCase.handle})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = router.scopedJobManage(ctx, string(args)); err == nil {
				t.Fatalf("op=%s handle=%q（%s）必须报未知句柄",
					op, testCase.handle, testCase.name)
			}
		}
	}

	// 对照组：本表自己的句柄照常可用（拒绝不能连自己人都挡掉）。
	args, err := json.Marshal(map[string]interface{}{"op": "observe", "handle": own})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := router.scopedJobManage(ctx, string(args)); err != nil {
		t.Fatalf("本表句柄 %q 不该被拒：%v", own, err)
	}
}

// TestJobManageAcceptsRegisteredSubagentHandles：已登记的子代理作业句柄现在由 job_*
// 同一张表管理（plan §4.8 改动 4：删除跨表拒绝与跳过）。
func TestJobManageAcceptsRegisteredSubagentHandles(t *testing.T) {
	router := asyncTestRouter(t, true)
	ctx := asyncTestCtx(t.TempDir(), "sess-ns-merge")
	handle, err := router.AddSubagentJob(JobSpec{
		SessionID: "sess-ns-merge", Title: "子代理作业", Command: "probe",
	}, nil)
	if err != nil {
		t.Fatalf("AddSubagentJob: %v", err)
	}
	out, err := router.scopedJobManage(ctx, `{"op":"observe","handle":"`+handle+`"}`)
	if err != nil {
		t.Fatalf("job_* 必须接受同一张表里的子代理句柄 %q: %v", handle, err)
	}
	if !strings.Contains(string(out), handle) {
		t.Fatalf("观察结果必须包含句柄 %q: %s", handle, out)
	}
}

// TestBgManageObserveIncludesSubagentJobs：job_list() 无句柄列表现在把同表的
// 子代理作业一并列出（旧口径是跳过；plan §4.8 改动 4 反转）。
func TestBgManageObserveIncludesSubagentJobs(t *testing.T) {
	router := asyncTestRouter(t, true)
	ctx := asyncTestCtx(t.TempDir(), "sess-observe-filter")

	toolHandle := dispatchForTest(t, router, ctx, "echo tool-job").Handle
	waitAsyncTerminalForTest(t, router, toolHandle)

	subHandle, err := router.AddSubagentJob(JobSpec{
		SessionID: "sess-observe-filter",
		Title:     "fork subagent task",
		Command:   "probe",
	}, func() {})
	if err != nil {
		t.Fatalf("AddSubagentJob: %v", err)
	}

	out, err := router.scopedJobManage(ctx, `{"op":"observe"}`)
	if err != nil {
		t.Fatalf("job_* observe: %v", err)
	}
	if !strings.Contains(out, toolHandle) {
		t.Fatalf("job_* observe 缺少后台工具作业 %s: %q", toolHandle, out)
	}
	if !strings.Contains(out, subHandle) {
		t.Fatalf("job_* observe 必须包含子代理作业 %s（一张作业表）: %q", subHandle, out)
	}
}

// assertNamespace 断言句柄属于期望的命名空间（失败时直接说出句柄与期望，便于定位）。
func assertNamespace(t *testing.T, handle string, want dto.JobNamespace) {
	t.Helper()
	namespace, known := dto.JobNamespaceOf(handle)
	if !known || namespace != want {
		t.Fatalf("句柄 %q 的命名空间 = (%q, %v)，want (%q, true)", handle, namespace, known, want)
	}
}
