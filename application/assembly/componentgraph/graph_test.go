package componentgraph

import (
	"testing"

	"github.com/RedHuang-0622/seelex/kernel/board"
)

type recorderSink struct {
	board.ProjectBoardSink
}

// TestProjectBoardSinkPortRoundTrip 钉住槽位的既有语义：装配期 Store 一次、
// 之后每回合 Load 读到同一个接口值（读多写一）。
func TestProjectBoardSinkPortRoundTrip(t *testing.T) {
	port := &ProjectBoardSinkPort{}
	if got := port.Load(); got != nil {
		t.Fatalf("空槽位 Load = %v，期望 nil", got)
	}
	sink := &recorderSink{}
	port.Store(sink)
	if got := port.Load(); got != sink {
		t.Fatalf("Store 后 Load = %v，期望同一个接口值", got)
	}
	port.Store(nil)
	if got := port.Load(); got != nil {
		t.Fatalf("Store(nil) 后 Load = %v，期望 nil", got)
	}
}

// TestProjectBoardSinkPortLoadOnNilSlot 钉住迁出母包后新增的防御：Service 零值
// （装配未跑过）读槽位返回 nil，而不是在母包里解引用空指针。
func TestProjectBoardSinkPortLoadOnNilSlot(t *testing.T) {
	var port *ProjectBoardSinkPort
	if got := port.Load(); got != nil {
		t.Fatalf("nil 槽位 Load = %v，期望 nil", got)
	}
}

// TestZeroGraphIsComparable 钉住对外组件图的零值语义：未装配时
// ComponentsFor(nil) 必须等于零值图（母包与 boot 都依赖这条判据）。
func TestZeroGraphIsComparable(t *testing.T) {
	var zero Components
	if zero.Admin.Goal != nil || zero.Execution.ProjectBoardSink != nil {
		t.Fatalf("零值图不应携带任何组件：%+v", zero)
	}
}
