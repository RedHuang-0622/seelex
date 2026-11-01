// 恢复点记录落在 `<git-dir>/seelex/checkpoints/<id>.json`：跟仓库走、不进工作树
// （所以不会污染 `git status`、也不会被 `git clean` 误删），也不新开一个数据根。
//
// 为什么不做成 git 提交里的元数据：恢复点要能被"人"在一次回滚里直接读出来
// （id → ref/base/会话坐标），塞进提交对象就只能靠 git 命令反向解析，阅读成本更高。
package checkpoint

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// PointStore 是恢复点记录的读写面（文件实现见 `PointFiles`）。
type PointStore interface {
	Save(point Point) error
	Load(gitDir, id string) (Point, error)
	Latest(gitDir string) (Point, error)
}

// PointFiles 把恢复点按 JSON 落在 git 目录里。
type PointFiles struct{}

// Dir 返回恢复点目录（`<git-dir>/seelex/checkpoints`）。
func (PointFiles) Dir(gitDir string) string {
	return filepath.Join(gitDir, "seelex", "checkpoints")
}

// Save 原子写一条记录（同 id 覆盖：恢复点是幂等坐标，不是事件日志）。
func (store PointFiles) Save(point Point) error {
	gitDir, err := resolveGitDir(point.Worktree.Root)
	if err != nil {
		return err
	}
	if err := point.validate(); err != nil {
		return err
	}
	payload, err := json.MarshalIndent(point, "", "  ")
	if err != nil {
		return fmt.Errorf("checkpoint: encode point %q: %w", point.ID, err)
	}
	dir := store.Dir(gitDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, point.ID+".json")
	temp := path + ".tmp"
	if err := os.WriteFile(temp, payload, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

// Load 读一条记录；不存在 = ErrPointNotFound。
func (store PointFiles) Load(gitDir, id string) (Point, error) {
	path := filepath.Join(store.Dir(gitDir), strings.TrimSpace(id)+".json")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Point{}, fmt.Errorf("%w: %q", ErrPointNotFound, id)
	}
	if err != nil {
		return Point{}, err
	}
	var point Point
	if err := json.Unmarshal(data, &point); err != nil {
		return Point{}, fmt.Errorf("checkpoint: decode point %q: %w", id, err)
	}
	return point, nil
}

// Latest 返回创建时间最晚的恢复点（"一键回滚"的默认目标）。
func (store PointFiles) Latest(gitDir string) (Point, error) {
	entries, err := os.ReadDir(store.Dir(gitDir))
	if errors.Is(err, fs.ErrNotExist) {
		return Point{}, fmt.Errorf("%w: %s 里还没有恢复点", ErrPointNotFound, store.Dir(gitDir))
	}
	if err != nil {
		return Point{}, err
	}
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		ids = append(ids, strings.TrimSuffix(entry.Name(), ".json"))
	}
	if len(ids) == 0 {
		return Point{}, fmt.Errorf("%w: %s 里还没有恢复点", ErrPointNotFound, store.Dir(gitDir))
	}
	points := make([]Point, 0, len(ids))
	for _, id := range ids {
		point, err := store.Load(gitDir, id)
		if err != nil {
			continue
		}
		points = append(points, point)
	}
	if len(points) == 0 {
		return Point{}, fmt.Errorf("%w: 记录都不可读", ErrPointNotFound)
	}
	sort.Slice(points, func(i, j int) bool { return points[i].CreatedAt.After(points[j].CreatedAt) })
	return points[0], nil
}

// resolveGitDir 由工作树根回答 git 目录（不缓存：同一进程里可能有多棵工作树）。
func resolveGitDir(root string) (string, error) {
	git := &Git{}
	return git.GitDir(root)
}
