package memory

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	storememory "github.com/RedHuang-0622/seelex/store/memory"
)

// isolatedMemoryPort 用于 D4 端到端工具隔离测试：直接落真 store/memory 文件。
type isolatedMemoryPort struct {
	dataRoot    string
	projectBase string
}

func (p isolatedMemoryPort) baseFor(ctx context.Context, scope string) (string, error) {
	resolved, dotID, err := ResolveMemoryScope(ctx, scope)
	if err != nil {
		return "", err
	}
	switch resolved {
	case storememory.ScopeDot:
		return storememory.DotBaseDir(p.dataRoot, dotID), nil
	case storememory.ScopeGlobal:
		return p.dataRoot, nil
	case storememory.ScopeProject:
		return p.projectBase, nil
	default:
		return "", errors.New("unknown scope")
	}
}

func (p isolatedMemoryPort) Apply(ctx context.Context, change storememory.Change) (storememory.Receipt, error) {
	base, err := p.baseFor(ctx, change.Scope)
	if err != nil {
		return storememory.Receipt{}, err
	}
	return storememory.Apply(base, change)
}

func (p isolatedMemoryPort) Load(ctx context.Context, scope string) (storememory.State, error) {
	base, err := p.baseFor(ctx, scope)
	if err != nil {
		return storememory.State{}, err
	}
	return storememory.Load(base, scope)
}

// TestDotMemoryIsolatedFromProject —— D4 之二：
// Dot 对话写入的专属记忆，普通任务会话读不到、搜不到，请求 scope=dot 显式拒绝。
func TestDotMemoryIsolatedFromProject(t *testing.T) {
	port := isolatedMemoryPort{
		dataRoot:    t.TempDir(),
		projectBase: filepath.Join(t.TempDir(), ".seelex"),
	}
	dotCtx := WithDotConversation(context.Background(), "dot-alpha")
	taskCtx := context.Background()

	write := WriteHandler(port)
	read := ReadHandler(port)
	search := SearchHandler(port)
	del := DeleteHandler(port)

	// Dot 对话写入 dot 记忆成功。
	if _, err := write(dotCtx, `{"scope":"dot","id":"dot-only","title":"Dot 私有事实","body":"只有 dot-alpha 知道"}`); err != nil {
		t.Fatalf("dot write: %v", err)
	}
	out, err := read(dotCtx, `{"scope":"dot","id":"dot-only"}`)
	if err != nil || !strings.Contains(out, "只有 dot-alpha 知道") {
		t.Fatalf("dot read = %q err=%v", out, err)
	}

	// 普通任务会话尝试访问 scope=dot（读/搜/写/删）一律显式拒绝。
	if _, err := read(taskCtx, `{"scope":"dot"}`); !errors.Is(err, ErrMemoryScopeIsolated) {
		t.Fatalf("task read(dot) err=%v, want ErrMemoryScopeIsolated", err)
	}
	if _, err := search(taskCtx, `{"scope":"dot","query":"dot"}`); !errors.Is(err, ErrMemoryScopeIsolated) {
		t.Fatalf("task search(dot) err=%v, want ErrMemoryScopeIsolated", err)
	}
	if _, err := write(taskCtx, `{"scope":"dot","id":"x","title":"t","body":"b"}`); !errors.Is(err, ErrMemoryScopeIsolated) {
		t.Fatalf("task write(dot) err=%v, want ErrMemoryScopeIsolated", err)
	}
	if _, err := del(taskCtx, `{"scope":"dot","id":"dot-only"}`); !errors.Is(err, ErrMemoryScopeIsolated) {
		t.Fatalf("task delete(dot) err=%v, want ErrMemoryScopeIsolated", err)
	}

	// 普通任务会话读 project / global 不会看到 dot 记忆。
	projOut, err := read(taskCtx, `{"scope":"project"}`)
	if err != nil || strings.Contains(projOut, "dot-only") {
		t.Fatalf("task read(project) leaked dot memory: %q err=%v", projOut, err)
	}
}

// TestProjectMemoryInvisibleToDot —— D4 之一：
// 项目/全局记忆对 Dot 对话不可见，Dot 对话请求 scope=project/global 显式拒绝。
func TestProjectMemoryInvisibleToDot(t *testing.T) {
	port := isolatedMemoryPort{
		dataRoot:    t.TempDir(),
		projectBase: filepath.Join(t.TempDir(), ".seelex"),
	}
	dotCtx := WithDotConversation(context.Background(), "dot-alpha")
	taskCtx := context.Background()

	write := WriteHandler(port)
	read := ReadHandler(port)
	search := SearchHandler(port)
	del := DeleteHandler(port)

	// 任务会话写入 project 与 global 记忆。
	if _, err := write(taskCtx, `{"scope":"project","id":"proj-secret","title":"项目规范","body":"内部约定"}`); err != nil {
		t.Fatalf("task write(project): %v", err)
	}
	if _, err := write(taskCtx, `{"scope":"global","id":"glob-secret","title":"全局偏好","body":"全局约定"}`); err != nil {
		t.Fatalf("task write(global): %v", err)
	}

	// Dot 对话请求 project / global（读/搜/写/删）全部显式拒绝。
	for _, scope := range []string{"project", "global"} {
		if _, err := read(dotCtx, `{"scope":"`+scope+`"}`); !errors.Is(err, ErrMemoryScopeIsolated) {
			t.Fatalf("dot read(%s) err=%v, want ErrMemoryScopeIsolated", scope, err)
		}
		if _, err := search(dotCtx, `{"scope":"`+scope+`","query":"约定"}`); !errors.Is(err, ErrMemoryScopeIsolated) {
			t.Fatalf("dot search(%s) err=%v, want ErrMemoryScopeIsolated", scope, err)
		}
		if _, err := write(dotCtx, `{"scope":"`+scope+`","id":"leak","title":"t","body":"b"}`); !errors.Is(err, ErrMemoryScopeIsolated) {
			t.Fatalf("dot write(%s) err=%v, want ErrMemoryScopeIsolated", scope, err)
		}
		if _, err := del(dotCtx, `{"scope":"`+scope+`","id":"proj-secret"}`); !errors.Is(err, ErrMemoryScopeIsolated) {
			t.Fatalf("dot delete(%s) err=%v, want ErrMemoryScopeIsolated", scope, err)
		}
	}

	// Dot 对话读自己 scope=dot 不会看到 project/global 内容。
	dotOut, err := read(dotCtx, `{"scope":"dot"}`)
	if err != nil || strings.Contains(dotOut, "proj-secret") || strings.Contains(dotOut, "glob-secret") {
		t.Fatalf("dot read(dot) leaked project/global memory: %q err=%v", dotOut, err)
	}
}
