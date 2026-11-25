package sessiondapp

// sessiond_record_output_test.go —— P1「正文落点」的判据。
//
// 为什么这组用例必须存在：正文全文只活在子进程的 `lastText` 里，而记录（`Record.ResultJSON`）
// 守着 8KiB 内联口径（`subsessionResultInlineLimit`）——超限只留字节数 + sha256。于是
// "子代理的完整产出能回传给主 agent"这件事，全押在收口时这一笔落盘上；它错了，长正文
// 就在收口那一刻蒸发，而所有既有用例仍然绿（因为它们看的是 Summary 预览）。

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSubsessionRecordPersistOutputWritesFullText(t *testing.T) {
	dir := t.TempDir()
	// 落点目录刻意**不存在**：真实场景里会话目录重启后可能已被清掉，
	// 落盘这一笔要自己建目录，不能要求调用方先建。
	path := filepath.Join(dir, "teamwork", "jobs", "probe-1.log")
	body := strings.Repeat("正文", 12000) // ≈ 72KiB，远超 8KiB 内联上限
	rec := &subsessionRecord{outputPath: path, lastText: body, out: io.Discard}

	rec.persistOutput()

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("正文没落到派工方给的路径 %q: %v", path, err)
	}
	if string(got) != body {
		t.Fatalf("落盘正文与子进程那一轮不符：got %d 字节，want %d 字节", len(got), len(body))
	}
	// 半截正文比读不到更坏：临时文件必须已经改名走掉，不留在落点旁边。
	if _, err := os.Stat(path + ".partial"); !os.IsNotExist(err) {
		t.Fatalf("临时文件残留（父侧可能读到半截正文）：%v", err)
	}
}

func TestSubsessionRecordPersistOutputSkipsWhenNothingToWrite(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name string
		rec  *subsessionRecord
	}{
		{name: "无落点（老 spec）", rec: &subsessionRecord{lastText: "正文", out: io.Discard}},
		{name: "空正文", rec: &subsessionRecord{outputPath: filepath.Join(dir, "empty.log"), out: io.Discard}},
		{name: "只有空白正文", rec: &subsessionRecord{outputPath: filepath.Join(dir, "blank.log"), lastText: "  \n", out: io.Discard}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.rec.persistOutput()
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatalf("读临时目录失败: %v", err)
			}
			for _, e := range entries {
				t.Fatalf("不该造文件（空产出 ≠ 产出为空）：多出了 %q", e.Name())
			}
		})
	}
}
