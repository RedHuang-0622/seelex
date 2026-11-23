package workspace

// connection_test.go —— 项目级 git 连接配置的三条硬判据：
//   1. 索引文件里**不含口令明文**（口令只在密文库，且是密文）；
//   2. 读面只给 `*Set` 布尔，明文只有运行时消费面能取；
//   3. 口令三态：nil = 不改 / 非空 = 写入 / 指向空串 = 清除。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newTestRepo 建一个落盘到临时目录的 Repo，返回它和索引/密文两个路径。
func newTestRepo(t *testing.T) (*Repo, string, string) {
	t.Helper()
	dir := t.TempDir()
	repo, err := NewRepoWithStore(dir)
	if err != nil {
		t.Fatalf("new repo: %v", err)
	}
	return repo, filepath.Join(dir, "workspace_index.json"), filepath.Join(dir, "workspace_secrets.json")
}

// seedWorkspace 造一个真实存在的项目目录并登记，返回工作区 ID。
func seedWorkspace(t *testing.T, repo *Repo) string {
	t.Helper()
	root := t.TempDir()
	info, err := repo.Create("演示项目", root, "")
	if err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	return info.ID
}

func TestSetConnectionKeepsPasswordOutOfIndex(t *testing.T) {
	repo, indexPath, secretPath := newTestRepo(t)
	id := seedWorkspace(t, repo)

	const gitPass = "ghp_token_should_never_appear_in_index"
	gitPassword := gitPass
	conn, err := repo.SetConnection(id, ConnectionUpdate{
		Git:         &GitAccess{Username: "git-bot", Kind: "https"},
		GitPassword: &gitPassword,
	})
	if err != nil {
		t.Fatalf("set connection: %v", err)
	}

	// 读面只报"有没有口令"
	if !conn.GitPass {
		t.Fatalf("password flags = git:%v, want true", conn.GitPass)
	}

	// 判据 1：索引文件里没有明文
	indexRaw, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("read index: %v", err)
	}
	if strings.Contains(string(indexRaw), gitPass) {
		t.Fatalf("index file must not contain secrets, found %q", gitPass)
	}
	if !strings.Contains(string(indexRaw), "git-bot") {
		t.Fatal("index file should carry the non-secret username")
	}

	// 判据 1b：密文文件里也没有明文（值必须是密文/编码串）
	secretRaw, err := os.ReadFile(secretPath)
	if err != nil {
		t.Fatalf("read secrets: %v", err)
	}
	if strings.Contains(string(secretRaw), gitPass) {
		t.Fatalf("secrets file must not contain plaintext, found %q", gitPass)
	}

	// 判据 2：运行时消费面能取到原文
	gotGit, err := repo.GitPassword(id)
	if err != nil {
		t.Fatalf("read git password: %v", err)
	}
	if gotGit != gitPass {
		t.Fatalf("git password = %q, want round-trip", gotGit)
	}
}

func TestConnectionPasswordTriState(t *testing.T) {
	repo, _, _ := newTestRepo(t)
	id := seedWorkspace(t, repo)

	original := "original-secret"
	if _, err := repo.SetConnection(id, ConnectionUpdate{
		Git:         &GitAccess{Username: "u", Kind: "https"},
		GitPassword: &original,
	}); err != nil {
		t.Fatalf("seed connection: %v", err)
	}

	// nil ⇒ 不改：只改用户名，口令必须还在
	if _, err := repo.SetConnection(id, ConnectionUpdate{
		Git: &GitAccess{Username: "u2", Kind: "https"},
	}); err != nil {
		t.Fatalf("update username: %v", err)
	}
	if got, _ := repo.GitPassword(id); got != original {
		t.Fatalf("nil password must keep the old one, got %q", got)
	}

	// 指向空串 ⇒ 清除
	empty := ""
	conn, err := repo.SetConnection(id, ConnectionUpdate{GitPassword: &empty})
	if err != nil {
		t.Fatalf("clear password: %v", err)
	}
	if conn.GitPass {
		t.Fatal("git_password_set must be false after clearing")
	}
	if got, _ := repo.GitPassword(id); got != "" {
		t.Fatalf("cleared password = %q, want empty", got)
	}
}

func TestSetConnectionValidation(t *testing.T) {
	repo, _, _ := newTestRepo(t)
	id := seedWorkspace(t, repo)

	cases := []struct {
		name    string
		update  ConnectionUpdate
		wantErr bool
	}{
		{"git 方式非法", ConnectionUpdate{Git: &GitAccess{Username: "x", Kind: "ftp"}}, true},
		{"空配置 = 清空", ConnectionUpdate{Git: &GitAccess{}}, false},
		{"正常", ConnectionUpdate{Git: &GitAccess{Username: "u", Kind: "ssh"}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := repo.SetConnection(id, tc.update)
			if tc.wantErr && err == nil {
				t.Fatal("expected error")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestDeleteDropsSecrets(t *testing.T) {
	repo, _, secretPath := newTestRepo(t)
	id := seedWorkspace(t, repo)
	password := "to-be-forgotten"
	if _, err := repo.SetConnection(id, ConnectionUpdate{
		Git:         &GitAccess{Username: "u"},
		GitPassword: &password,
	}); err != nil {
		t.Fatalf("set connection: %v", err)
	}
	if err := repo.Delete(id); err != nil {
		t.Fatalf("delete: %v", err)
	}
	raw, err := os.ReadFile(secretPath)
	if err != nil {
		t.Fatalf("read secrets: %v", err)
	}
	if strings.Contains(string(raw), id) {
		t.Fatalf("secrets for %q must be dropped with the workspace: %s", id, raw)
	}
}

// TestConnectionSurvivesReload 证明重启后连接配置还在（索引 + 密文档都要读回）。
func TestConnectionSurvivesReload(t *testing.T) {
	dir := t.TempDir()
	repo, err := NewRepoWithStore(dir)
	if err != nil {
		t.Fatalf("new repo: %v", err)
	}
	id := seedWorkspace(t, repo)
	password := "persisted-secret"
	if _, err := repo.SetConnection(id, ConnectionUpdate{
		Git:         &GitAccess{Username: "bot", Kind: "ssh"},
		GitPassword: &password,
	}); err != nil {
		t.Fatalf("set connection: %v", err)
	}

	reloaded, err := NewRepoWithStore(dir)
	if err != nil {
		t.Fatalf("reload repo: %v", err)
	}
	conn, err := reloaded.Connection(id)
	if err != nil {
		t.Fatalf("connection after reload: %v", err)
	}
	if conn.Git == nil || conn.Git.Username != "bot" || conn.Git.Kind != "ssh" {
		t.Fatalf("git access lost across reload: %+v", conn.Git)
	}
	if !conn.GitPass {
		t.Fatal("git password must survive reload")
	}
	if got, _ := reloaded.GitPassword(id); got != password {
		t.Fatalf("password after reload = %q", got)
	}
}
