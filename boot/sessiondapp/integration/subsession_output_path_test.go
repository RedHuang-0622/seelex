package integration

// subsession_output_path_test.go —— A1 的**端到端**判据（2026-11-25 生命周期修复 P1）。
//
// 为什么这条用例必须是真进程：正文落点的整条链只在真子进程上才成立——
//   父派活带 output_path → `--spec` 落到子进程 → 子进程收口把 `lastText` 全文写盘
//   → 父侧（同时也是产品）读回同一份文件。
// 进程内的假 spawner 验不到"spec 里那一格有没有真的传过去"，也验不到"子进程是自己写的"。
//
// 两条判据一起钉：
//   A1  正文 ≥ 20KiB（远超记录 8KiB 内联上限）时，落点文件里是**完整正文**；
//   A2  同一次收口的记录**不膨胀**——Summary 仍是有界预览，ResultJSON 仍是摘要口径。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/backend/workunit"
	. "github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestSubsessionWritesFullBodyToOutputPath(t *testing.T) {
	requireTaskProcessGate(t)
	rig := newTaskRig(t, false)

	// 一段"记录塞不下"的长正文：约 24KiB（`子代理长正文-` 按 UTF-8 是 22 字节/段）。
	body := strings.Repeat("子代理长正文-", 1100)
	if len(body) <= 8<<10 {
		t.Fatalf("用例正文只有 %d 字节，没超过记录内联上限（8KiB），这条用例就白跑了", len(body))
	}
	rig.provider.mu.Lock()
	rig.provider.answer = body
	rig.provider.mu.Unlock()

	subID := "impl-wi-output-path"
	outPath := filepath.Join(t.TempDir(), "teamwork", "jobs", "probe-output-1.log")
	process, err := rig.spawner.Spawn(context.Background(), workunit.SubsessionSpawnRequest{
		ParentSessionID: taskParentSession,
		SubSessionID:    subID,
		Kind:            workunit.KindTeammate,
		RoleName:        "impl",
		WorkItemID:      "wi-output-path",
		Member:          dto.TeamMember{RoleName: "impl", ToolsPolicy: ToolsPolicyReadOnly},
		Task:            taskInputText("落点"),
		TaskTurnID:      subID + "-turn-1",
		Deadline:        rig.taskDeadline,
		// 这一格就是 P1 的全部：父给路径，子进程收口时把全文写进去。
		OutputPath: outPath,
	})
	if err != nil {
		t.Fatalf("起子进程失败 sub=%s：%v\n回显:\n%s", subID, err, rig.logs.String())
	}

	exit := process.Wait()
	if exit.Err != nil || exit.ExitCode != 0 {
		t.Fatalf("子进程没有正常收口：exit=%d err=%v\n回显:\n%s", exit.ExitCode, exit.Err, rig.logs.String())
	}

	// A1：落点文件里必须是**完整正文**，逐字节等于 provider 给的那一段。
	written, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("落点文件没写出来（%s）：%v\n回显:\n%s", outPath, err, rig.logs.String())
	}
	if string(written) != body {
		sum := sha256.Sum256(written)
		t.Fatalf("落点文件不是完整正文：盘上 %d 字节（sha256:%s），正文 %d 字节",
			len(written), hex.EncodeToString(sum[:8]), len(body))
	}
	// 顺带钉住"它比记录内联上限大"——否则这条用例证明不了任何东西。
	if len(written) <= 8<<10 {
		t.Fatalf("落点只有 %d 字节，没超过 8KiB 内联上限", len(written))
	}

	// A2：记录**没有**因为落点而变胖——Summary 仍是有界预览，ResultJSON 仍按摘要口径。
	//
	// 这里不断言"Summary 等于某段正文的 ClipPreview"：预览窗口是收口面自己的口径
	// （回合预览 + 终态预览两处），钉死具体长度只会把用例钉在别人的实现细节上。
	// 要证明的是**量级**：正文 24KiB 落进落点，记录里剩的是几百字节的预览。
	record := rig.diskRecord(subID)
	if len(record.Summary) >= len(written) || len(record.Summary) > 8<<10 {
		t.Fatalf("记录 Summary 被写成了正文量级：%d 字节（正文 %d 字节，口径上限 8KiB）",
			len(record.Summary), len(written))
	}
	if len(record.ResultJSON) > 8<<10+512 {
		t.Fatalf("ResultJSON 被写成全文了（%d 字节）：记录只留摘要，正文归落点", len(record.ResultJSON))
	}
	t.Logf("落点 %d 字节 / 记录 Summary %d 字节 / ResultJSON %d 字节",
		len(written), len(record.Summary), len(record.ResultJSON))
}
