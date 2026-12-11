package pointer

import (
	"testing"
	"time"
)

// TestPointerAuthorizationMatrix12Cells —— 行为矩阵（§4.1）：
// owner × guest × 无指针 × 4 动作（continue/end/delete/share）共 12 格。
func TestPointerAuthorizationMatrix12Cells(t *testing.T) {
	ptr := &Pointer{
		ID:        "ptr-1",
		SessionID: "sess-1",
		Owner:     "dot-owner",
		Grants:    map[string][]string{"dot-guest": {GrantContinue, GrantEnd}},
		State:     PointerStateActive,
	}
	cases := []struct {
		name     string
		caller   string
		ptr      *Pointer
		op       string
		wantCode string // "" 表示放行
	}{
		{"owner-continue", "dot-owner", ptr, PointerOpContinue, ""},
		{"owner-end", "dot-owner", ptr, PointerOpEnd, ""},
		{"owner-delete", "dot-owner", ptr, PointerOpDelete, ""},
		{"owner-share", "dot-owner", ptr, PointerOpShare, ""},

		{"guest-continue", "dot-guest", ptr, PointerOpContinue, ""},
		{"guest-end", "dot-guest", ptr, PointerOpEnd, ""},
		{"guest-delete", "dot-guest", ptr, PointerOpDelete, RefusalGuestCannotDelete},
		{"guest-share", "dot-guest", ptr, PointerOpShare, RefusalNotInJurisdiction},

		{"none-continue", "dot-stranger", nil, PointerOpContinue, RefusalNotInJurisdiction},
		{"none-end", "dot-stranger", nil, PointerOpEnd, RefusalNotInJurisdiction},
		{"none-delete", "dot-stranger", nil, PointerOpDelete, RefusalNotInJurisdiction},
		{"none-share", "dot-stranger", nil, PointerOpShare, RefusalNotInJurisdiction},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := AuthorizePointerOp(tc.caller, tc.ptr, tc.op)
			got := JurisdictionCodeOf(err)
			if got != tc.wantCode {
				t.Fatalf("AuthorizePointerOp(%s, %s) code=%q (err=%v), want %q", tc.caller, tc.op, got, err, tc.wantCode)
			}
		})
	}
}

// TestNormalizeGrantsRejectsDeleteAndUnknownOps 钉 grants 封闭词表：
// 只允许 continue / end，delete 与未知动作结构性拒绝；合法输入去重排序。
func TestNormalizeGrantsRejectsDeleteAndUnknownOps(t *testing.T) {
	normalized, err := NormalizeGrantOps([]string{GrantEnd, GrantContinue, GrantContinue})
	if err != nil {
		t.Fatalf("NormalizeGrantOps: %v", err)
	}
	if len(normalized) != 2 || normalized[0] != GrantContinue || normalized[1] != GrantEnd {
		t.Fatalf("normalized = %v, want [continue end] 去重且有序", normalized)
	}
	for _, ops := range [][]string{nil, {PointerOpDelete}, {"admin"}, {""}} {
		if _, err := NormalizeGrantOps(ops); err == nil {
			t.Errorf("NormalizeGrantOps(%v) 必须拒绝", ops)
		}
	}
	if _, err := NormalizeGrants("dot-owner", map[string][]string{"dot-owner": {GrantContinue}}); err == nil {
		t.Error("owner 出现在 grants 中必须拒绝")
	}
	if _, err := NormalizeGrants("dot-owner", map[string][]string{"  ": {GrantContinue}}); err == nil {
		t.Error("空 guest 必须拒绝")
	}
}

// TestFoldPointersKeepsFirstCreatedAtAndRejectsUnknownState 钉账本折叠：
// 后续行缺 CreatedAt 时沿用首次登记时间；未知状态整批报错。
func TestFoldPointersKeepsFirstCreatedAtAndRejectsUnknownState(t *testing.T) {
	first := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	folded, err := FoldPointers([]Pointer{
		{ID: "ptr-1", SessionID: "sess-1", Owner: "dot-owner", State: PointerStateActive, CreatedAt: first},
		{ID: "ptr-1", SessionID: "sess-1", Owner: "dot-owner", State: PointerStateEnd, Grants: map[string][]string{" dot-guest ": {GrantEnd}}},
	})
	if err != nil {
		t.Fatalf("FoldPointers: %v", err)
	}
	got, ok := folded["ptr-1"]
	if !ok || got.State != PointerStateEnd || !got.CreatedAt.Equal(first) {
		t.Fatalf("folded = %+v ok=%v, want end 且沿用首次 CreatedAt", got, ok)
	}
	if !got.HasGrant("dot-guest", GrantEnd) || got.HasGrant("dot-guest", GrantContinue) || got.HasGrant("dot-guest", PointerOpDelete) {
		t.Fatalf("HasGrant 判定漂移: %+v", got)
	}
	if _, err := FoldPointers([]Pointer{{ID: "ptr-2", SessionID: "sess-2", Owner: "dot-owner", State: "paused"}}); err == nil {
		t.Error("未知状态必须拒绝")
	}
}

// TestCloneDetachesGrantsMap 钉深拷贝：改副本的 grants 不污染原记录。
func TestCloneDetachesGrantsMap(t *testing.T) {
	origin := Pointer{ID: "ptr-1", Owner: "dot-owner", State: PointerStateActive, Grants: map[string][]string{"dot-guest": {GrantEnd}}}
	copied := origin.Clone()
	copied.Grants["dot-other"] = []string{GrantContinue}
	if _, polluted := origin.Grants["dot-other"]; polluted {
		t.Fatal("Clone 之后修改副本污染了原记录的 Grants")
	}
}
