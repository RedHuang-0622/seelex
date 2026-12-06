package gui

import (
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// overlayPrefixes 是允许被外置目录逐文件覆盖的前端目录：离线大组件（vendor）、
// 品牌图（assets）与主题（themes）。其余文件永远走内嵌。
var overlayPrefixes = []string{"vendor", "assets", "themes"}

// frontendAssets 返回前端资源根：内嵌核心 + 可选的外部目录。
//
// 外部目录保留离线大组件（避免把约 5.7 MiB 的 mermaid/pdf/xterm 载荷塞进
// 可执行文件），并允许用户就地替换品牌图与主题资源。覆盖是**逐文件**的：
// 外置没有的文件继续走内嵌，所以"只放一张 logo"不会让同目录其它文件变空。
// 找不到外置目录时仍启动，相关预览按前端既有降级分支显示“组件未加载”。
func frontendAssets() (fs.FS, error) {
	base, err := fs.Sub(embeddedFrontend, "frontend/dist")
	if err != nil {
		return nil, err
	}
	if dir := strings.TrimSpace(os.Getenv("SEELEX_FRONTEND_DIR")); dir != "" {
		if info, statErr := os.Stat(dir); statErr != nil || !info.IsDir() {
			log.Printf("GUI frontend dir %q 不可用（%v）；继续使用内嵌前端资源", dir, statErr)
		}
	}

	externals := make([]fs.FS, 0, 2)
	seen := make(map[string]bool, 2)
	add := func(root string) {
		if root == "" || seen[root] {
			return
		}
		seen[root] = true
		externals = append(externals, os.DirFS(root))
	}

	if vendor := locateFrontendVendor(); vendor != "" {
		add(vendor)
	} else {
		log.Printf("GUI vendor assets not found; mermaid/pdf/docx/terminal vendor features may be unavailable")
	}
	add(locateFrontendBrand())

	if len(externals) == 0 {
		return base, nil
	}
	return frontendOverlayFS{base: base, externals: externals}, nil
}

// frontendResourceRoots 返回前端资源根在责任链上的候选（按优先级、去重保序）：
//
//  1. $SEELEX_FRONTEND_DIR            显式环境变量
//  2. <exe>/frontend/dist、<exe>/frontend   发行包自带
//  3. 逐级祖先 <parent>/gui/frontend/dist    开发仓库（exe 在 dist/bin 里也能找到）
//  4. <cwd>/gui/frontend/dist、<cwd>/frontend/dist   go run / 仓库根启动
//
// 这是本仓库**唯一**的前端"找资源"链：vendor 与品牌/主题两个消费面都从它取根，
// 不许再长出第二套。
func frontendResourceRoots() []string {
	candidates := make([]string, 0, 8)
	if dir := strings.TrimSpace(os.Getenv("SEELEX_FRONTEND_DIR")); dir != "" {
		candidates = append(candidates, dir)
	}
	if executable, err := os.Executable(); err == nil {
		dir := filepath.Dir(executable)
		candidates = append(candidates,
			filepath.Join(dir, "frontend", "dist"),
			filepath.Join(dir, "frontend"),
		)
		for parent := dir; ; parent = filepath.Dir(parent) {
			candidates = append(candidates, filepath.Join(parent, "gui", "frontend", "dist"))
			next := filepath.Dir(parent)
			if next == parent {
				break
			}
		}
	}
	if workdir, err := os.Getwd(); err == nil {
		candidates = append(candidates,
			filepath.Join(workdir, "gui", "frontend", "dist"),
			filepath.Join(workdir, "frontend", "dist"),
		)
	}

	seen := make(map[string]bool, len(candidates))
	roots := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		candidate = filepath.Clean(candidate)
		if seen[candidate] {
			continue
		}
		seen[candidate] = true
		roots = append(roots, candidate)
	}
	return roots
}

// locateFrontendVendor 返回第一个带完整离线 vendor 的前端根（探针：
// vendor/mermaid/mermaid.min.js）。行为与探针保持不变，只是改为消费共享链。
func locateFrontendVendor() string {
	for _, root := range frontendResourceRoots() {
		if info, err := os.Stat(filepath.Join(root, "vendor", "mermaid", "mermaid.min.js")); err == nil && !info.IsDir() {
			return root
		}
	}
	return ""
}

// locateFrontendBrand 返回第一个带品牌图或主题目录的前端根。
//
// 探针只看目录存在（assets/ 或 themes/）：用户可能只放了一张 logo，
// 也可能只换了一套主题，两种都要能被发现。
func locateFrontendBrand() string {
	for _, root := range frontendResourceRoots() {
		for _, sub := range []string{"assets", "themes"} {
			if info, err := os.Stat(filepath.Join(root, sub)); err == nil && info.IsDir() {
				return root
			}
		}
	}
	return ""
}

// frontendOverlayFS 让 vendor/、assets/、themes/ 优先读外部目录（多个外置根按
// 链序 first-wins），其余文件继续走内嵌 FS；外置缺失的文件逐个回落内嵌。
type frontendOverlayFS struct {
	base      fs.FS
	externals []fs.FS
}

var (
	_ fs.FS         = frontendOverlayFS{}
	_ fs.ReadDirFS  = frontendOverlayFS{}
	_ fs.ReadFileFS = frontendOverlayFS{}
	_ fs.StatFS     = frontendOverlayFS{}
)

func (overlay frontendOverlayFS) Open(name string) (fs.File, error) {
	if isOverlayAsset(name) {
		for _, external := range overlay.externals {
			if file, err := external.Open(name); err == nil {
				return file, nil
			}
		}
	}
	return overlay.base.Open(name)
}

// ReadDir 对可覆盖目录返回**并集**（外置优先、内嵌补齐）。
//
// 旧口径是"外置独占"：外置目录里只有一张 logo 时，内嵌同目录的其它文件会在
// 列举里整体消失——那正是白屏的来源。
func (overlay frontendOverlayFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if !isOverlayAsset(name) {
		return fs.ReadDir(overlay.base, name)
	}
	seen := make(map[string]bool, 8)
	entries := make([]fs.DirEntry, 0, 8)
	for _, external := range overlay.externals {
		list, err := fs.ReadDir(external, name)
		if err != nil {
			continue
		}
		for _, entry := range list {
			if seen[entry.Name()] {
				continue
			}
			seen[entry.Name()] = true
			entries = append(entries, entry)
		}
	}
	list, baseErr := fs.ReadDir(overlay.base, name)
	if baseErr != nil && len(entries) == 0 {
		return nil, baseErr
	}
	for _, entry := range list {
		if seen[entry.Name()] {
			continue
		}
		seen[entry.Name()] = true
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}

func (overlay frontendOverlayFS) ReadFile(name string) ([]byte, error) {
	if isOverlayAsset(name) {
		for _, external := range overlay.externals {
			if data, err := fs.ReadFile(external, name); err == nil {
				return data, nil
			}
		}
	}
	return fs.ReadFile(overlay.base, name)
}

func (overlay frontendOverlayFS) Stat(name string) (fs.FileInfo, error) {
	if isOverlayAsset(name) {
		for _, external := range overlay.externals {
			if info, err := fs.Stat(external, name); err == nil {
				return info, nil
			}
		}
	}
	return fs.Stat(overlay.base, name)
}

// isOverlayAsset 判断一个前端路径是否属于可被外置覆盖的目录（含目录本身）。
func isOverlayAsset(name string) bool {
	for _, prefix := range overlayPrefixes {
		if name == prefix || strings.HasPrefix(name, prefix+"/") {
			return true
		}
	}
	return false
}
