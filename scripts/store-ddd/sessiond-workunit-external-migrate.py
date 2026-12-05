#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""M3-1（sessiond workunit 子批）外部依赖迁移脚本。

协议：docs/2026-10-27-store-ddd-split/external-change-protocol.md §6（唯一事实源）。
清单：docs/2026-10-27-store-ddd-split/impact/sessiond-workunit-external-deps.json

本批只做**机械迁移**，每一处改动都是「精确文本 → 精确文本」，命中次数必须与清单
一致，否则脚本立即失败（清单过期 / 树已漂移即停，不许猜）：

1. 根 `store` 包**不再 import** 领域包 `store/workunit`：
   - `NewWorkUnitSessionStore`（返回领域类型）改名为 `NewWorkUnitSessionRoots`
     （只返回路径适配器，根包不再认识领域类型）；
   - `Stores.WorkUnits` 字段与 `Router.workUnits` 字段删除；
   - 根包测试不再 import 领域包（组合用例移到外部测试包 store/workunit_roots_test.go）。
2. 组合根按角色打开记录存储：`boot/sessiondapp` 新增 `SessionAssembly.WorkUnits`，
   只有装配表声明 `AttachSubSessionStore` 的角色才打开（缺席 = 未装配，显式报错）。
3. 所有消费方改用新构造器
   （`storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(router))`）。

用法：

    python scripts/store-ddd/sessiond-workunit-external-migrate.py \\
        --manifest docs/2026-10-27-store-ddd-split/impact/sessiond-workunit-external-deps.json \\
        --checkpoint <checkpoint-sha> --worktree <worktree> \\
        --branch codex/store-ddd-sessiond-workunit --dry-run

    ... --apply
    ... --rollback <journal>

不访问网络，不读 secrets/config，不触碰用户数据（.seelex / dist / config）。
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import subprocess
import sys
import tempfile
from datetime import datetime, timezone
from pathlib import Path

WORKUNIT_PATH = "github.com/RedHuang-0622/seelex/store/workunit"
WORKUNIT_IMPORT_LINE = '\tstoreworkunit "' + WORKUNIT_PATH + '"\n'


# ---------------------------------------------------------------------------
# 新文件内容
# ---------------------------------------------------------------------------

NEW_WORKUNIT_ROOTS = '''package store

import (
\t"errors"
)

// WorkUnitSessionRoots 是 Session 存储布局到 WorkUnit 记录存储的唯一适配器。
// 它只解析显式作用域对应的主会话根；记录编码、原子写与缺失语义都在
// store/workunit。
//
// M3-1：根包**不再 import 领域包**（依赖方向单向）。本类型只实现领域包定义的
// 端口（store/workunit.SessionRootResolver），记录存储本体由组合根按角色需要
// 自行打开：workunit.NewSessionStore(store.NewWorkUnitSessionRoots(router))。
type WorkUnitSessionRoots struct {
\trouter *Router
}

// CurrentProjectID 返回解析器当前的稳定项目键（未装配时为空）。
func (roots WorkUnitSessionRoots) CurrentProjectID() string {
\tif roots.router == nil {
\t\treturn ""
\t}
\treturn roots.router.Workspace()
}

// WithSessionRoot 在显式项目/主会话作用域下解析主会话存储根并交给调用方。
func (roots WorkUnitSessionRoots) WithSessionRoot(projectID, sessionID string, fn func(root string) error) error {
\tif roots.router == nil {
\t\treturn errors.New("session storage: workunit roots are not assembled")
\t}
\treturn roots.router.withRepositoryAt(projectID, func(repository Repository, resolvedProjectID string) error {
\t\tlayout, ok := repository.(*jsonRepository)
\t\tif !ok {
\t\t\treturn errors.New("session storage: workunit records require session layout")
\t\t}
\t\tkey := Key{ProjectID: resolvedProjectID, SessionID: sessionID}
\t\tif err := key.Validate(); err != nil {
\t\t\treturn err
\t\t}
\t\treturn fn(layout.sessionDir(key))
\t})
}

// NewWorkUnitSessionRoots 构造绑定 Router 的 WorkUnit 会话根适配器。
//
// 根包只提供**路径适配**：记录存储本体在 store/workunit，由组合根按角色需要
// 自行打开（生产装配见 boot/sessiondapp 的 openWorkUnitSessionStore）。
func NewWorkUnitSessionRoots(router *Router) WorkUnitSessionRoots {
\treturn WorkUnitSessionRoots{router: router}
}
'''


NEW_WORKUNIT_ROOTS_TEST = '''package store_test

// workunit_roots_test.go — 根 store 的 **workunit 会话根适配器** 用例（外部测试包）。
//
// 为什么放在外部测试包：M3-1 之后根 `store` **不得** import 领域包
// `store/workunit`（依赖方向单向：领域包不反向依赖根包，根包也不再认识领域类型），
// 所以「根适配器 + 记录存储」的组合用例只能落在包外。
//
// 记录形状、原子写、缺失语义与写侧责任链由领域包自己的用例负责
// （store/workunit），这里只钉**适配器**这一格：路径口径、项目键口径与未装配语义。

import (
\t"errors"
\t"fmt"
\t"os"
\t"path/filepath"
\t"reflect"
\t"testing"
\t"time"

\t"github.com/RedHuang-0622/Seele/types"
\t"github.com/RedHuang-0622/seelex/store"
\tstoreroot "github.com/RedHuang-0622/seelex/store/root"
\tstoreworkunit "github.com/RedHuang-0622/seelex/store/workunit"
)

// newWorkUnitRootsFixture 打开一个指向临时数据根的 Router，并返回它的存储根。
//
// 数据根口径：NewRouter(dir) 把会话布局落在 <dir>/sessions-json
// （store/session 的 Normalize 是唯一拼接口径）。
func newWorkUnitRootsFixture(t *testing.T) (*store.Router, string) {
\tt.Helper()
\tdir := t.TempDir()
\trouter, err := store.NewRouter(dir)
\tif err != nil {
\t\tt.Fatalf("NewRouter: %v", err)
\t}
\tt.Cleanup(func() { _ = router.Close() })
\treturn router, filepath.Join(dir, "sessions-json")
}

// workUnitSessionStore 按生产组合根的同一路径构造记录存储（根适配器 + 领域包）。
func workUnitSessionStore(router *store.Router) *storeworkunit.SessionStore {
\treturn storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(router))
}

// workUnitTestMessages 造 n 条测试消息（根包同款夹具在 package store 内，包外不可见）。
func workUnitTestMessages(count int, role string) []types.Message {
\tmessages := make([]types.Message, 0, count)
\tfor index := 0; index < count; index++ {
\t\tcontent := fmt.Sprintf("m%d", index)
\t\tmessages = append(messages, types.Message{Role: role, Content: &content})
\t}
\treturn messages
}

// TestWorkUnitSessionRootsResolvesSessionDir 钉住适配器的路径口径：
// 显式项目 + 主会话 → <root>/project-<hash>/session-<hash>。
func TestWorkUnitSessionRootsResolvesSessionDir(t *testing.T) {
\trouter, root := newWorkUnitRootsFixture(t)
\troots := store.NewWorkUnitSessionRoots(router)
\tvar resolved string
\tif err := roots.WithSessionRoot("project-a", "sess_main", func(dir string) error {
\t\tresolved = dir
\t\treturn nil
\t}); err != nil {
\t\tt.Fatalf("WithSessionRoot: %v", err)
\t}
\twant := filepath.Join(root,
\t\t"project-"+storeroot.Hash("project-a"), "session-"+storeroot.Hash("sess_main"))
\tif resolved != want {
\t\tt.Fatalf("会话根 = %q，want %q", resolved, want)
\t}
}

// TestWorkUnitSessionRootsCurrentProjectID 钉住项目键口径：适配器返回 Router 的
// active workspace（未设置时为空）。
func TestWorkUnitSessionRootsCurrentProjectID(t *testing.T) {
\trouter, _ := newWorkUnitRootsFixture(t)
\troots := store.NewWorkUnitSessionRoots(router)
\tif got := roots.CurrentProjectID(); got != "" {
\t\tt.Fatalf("未设置 workspace 时项目键 = %q，want 空", got)
\t}
\trouter.SetWorkspace("project-w")
\tif got := roots.CurrentProjectID(); got != "project-w" {
\t\tt.Fatalf("项目键 = %q，want %q", got, "project-w")
\t}
}

// TestWorkUnitSessionRootsWithoutRouterFailsLoud 未装配时必须显式报错，不许静默成功。
func TestWorkUnitSessionRootsWithoutRouterFailsLoud(t *testing.T) {
\troots := store.NewWorkUnitSessionRoots(nil)
\tif got := roots.CurrentProjectID(); got != "" {
\t\tt.Fatalf("未装配时项目键 = %q，want 空", got)
\t}
\tif err := roots.WithSessionRoot("project-a", "sess-main", func(string) error { return nil }); err == nil {
\t\tt.Fatal("未装配时必须报错，不许静默成功")
\t}
}

// TestWorkUnitSessionStoreRoundTrip 钉住「根适配器 + 记录存储」的组合面：
// 记录按 <mainSessionID>-<subSessionID>.json 落盘并可读回。
func TestWorkUnitSessionStoreRoundTrip(t *testing.T) {
\trouter, root := newWorkUnitRootsFixture(t)
\tsessionStore := workUnitSessionStore(router)
\tmainID := "sess_main_test"
\tsubID := "node-deadbeef"

\trecord := storeworkunit.Record{
\t\tSchemaVersion: storeworkunit.SchemaVersion,
\t\tNodeID:        "fork-a",
\t\tSessionID:     subID,
\t\tMainSessionID: mainID,
\t\tGoal:          "inspect scope",
\t\tStatus:        "done",
\t\tSummary:       "ok",
\t\tHistory:       workUnitTestMessages(2, "sub"),
\t\tContextJSON:   []byte(`{"goal":"inspect scope"}`),
\t\tStagesJSON:    []byte(`[{"stage":"running"}]`),
\t\tResultJSON:    []byte(`{"status":"completed"}`),
\t\tStartedAt:     time.Now().UTC().Add(-time.Minute),
\t\tEndedAt:       time.Now().UTC(),
\t\tUpdatedAt:     time.Now().UTC(),
\t}
\tif err := sessionStore.Save("project-a", mainID, record); err != nil {
\t\tt.Fatalf("save node session: %v", err)
\t}

\t// 文件路径符合用户约定：主会话目录 subagents/ 下 <main>-<sub>.json。
\tmainDir := filepath.Join(root,
\t\t"project-"+storeroot.Hash("project-a"), "session-"+storeroot.Hash(mainID))
\tfilePath := filepath.Join(mainDir, storeworkunit.DirName, storeworkunit.FileName(mainID, subID))
\tif _, err := os.Stat(filePath); err != nil {
\t\tt.Fatalf("expected node session file at %s: %v", filePath, err)
\t}
\tif filepath.Base(filePath) != mainID+"-"+subID+".json" {
\t\tt.Fatalf("file name = %s, want %s-%s.json", filepath.Base(filePath), mainID, subID)
\t}

\tloaded, err := sessionStore.Load("project-a", mainID, subID)
\tif err != nil {
\t\tt.Fatalf("load node session: %v", err)
\t}
\tif loaded.NodeID != record.NodeID || loaded.Status != "done" || len(loaded.History) != 2 {
\t\tt.Fatalf("loaded = %+v", loaded)
\t}
\tif string(loaded.ContextJSON) != `{"goal":"inspect scope"}` {
\t\tt.Fatalf("context json = %s", loaded.ContextJSON)
\t}
}

// TestWorkUnitSessionStoreListFromMainIndex 验证从主会话索引直接列举全部子会话。
func TestWorkUnitSessionStoreListFromMainIndex(t *testing.T) {
\trouter, _ := newWorkUnitRootsFixture(t)
\tsessionStore := workUnitSessionStore(router)
\tmainID := "sess_main_list"
\tfor _, sub := range []string{"node-aaaa", "node-bbbb", "node-cccc"} {
\t\tif err := sessionStore.Save("project-a", mainID, storeworkunit.Record{
\t\t\tSchemaVersion: storeworkunit.SchemaVersion, NodeID: sub, SessionID: sub,
\t\t\tMainSessionID: mainID, Status: "done", UpdatedAt: time.Now().UTC(),
\t\t}); err != nil {
\t\t\tt.Fatalf("save %s: %v", sub, err)
\t\t}
\t}
\trecords, err := sessionStore.List("project-a", mainID)
\tif err != nil {
\t\tt.Fatalf("list node sessions: %v", err)
\t}
\tgot := make([]string, 0, len(records))
\tfor _, record := range records {
\t\tgot = append(got, record.SessionID)
\t}
\twant := []string{"node-aaaa", "node-bbbb", "node-cccc"}
\tif !reflect.DeepEqual(got, want) {
\t\tt.Fatalf("list = %v, want %v", got, want)
\t}
\t// 其它主会话索引下为空（互不串写）。
\tother, err := sessionStore.List("project-a", "sess_other")
\tif err != nil || len(other) != 0 {
\t\tt.Fatalf("other main index = %v err=%v, want empty", other, err)
\t}
}

// TestWorkUnitSessionStoreMissingAndDelete 验证缺失语义与删除。
func TestWorkUnitSessionStoreMissingAndDelete(t *testing.T) {
\trouter, _ := newWorkUnitRootsFixture(t)
\tsessionStore := workUnitSessionStore(router)
\tmainID := "sess_main_del"
\tif _, err := sessionStore.Load("project-a", mainID, "node-missing"); !errors.Is(err, storeworkunit.ErrNotFound) {
\t\tt.Fatalf("load missing = %v, want ErrNotFound", err)
\t}
\tif err := sessionStore.Save("project-a", mainID, storeworkunit.Record{
\t\tSchemaVersion: storeworkunit.SchemaVersion, NodeID: "n", SessionID: "node-1",
\t\tMainSessionID: mainID, Status: "failed", UpdatedAt: time.Now().UTC(),
\t}); err != nil {
\t\tt.Fatal(err)
\t}
\tif err := sessionStore.Delete("project-a", mainID, "node-1"); err != nil {
\t\tt.Fatalf("delete: %v", err)
\t}
\tif _, err := sessionStore.Load("project-a", mainID, "node-1"); !errors.Is(err, storeworkunit.ErrNotFound) {
\t\tt.Fatalf("load after delete = %v, want ErrNotFound", err)
\t}
}

// TestWorkUnitSessionStoreProjectIsolation 验证跨项目隔离。
func TestWorkUnitSessionStoreProjectIsolation(t *testing.T) {
\trouter, _ := newWorkUnitRootsFixture(t)
\tsessionStore := workUnitSessionStore(router)
\trecord := storeworkunit.Record{
\t\tSchemaVersion: storeworkunit.SchemaVersion, NodeID: "n", SessionID: "node-x",
\t\tMainSessionID: "sess_main", Status: "running", UpdatedAt: time.Now().UTC(),
\t}
\tif err := sessionStore.Save("project-a", "sess_main", record); err != nil {
\t\tt.Fatal(err)
\t}
\tif _, err := sessionStore.Load("project-b", "sess_main", "node-x"); !errors.Is(err, storeworkunit.ErrNotFound) {
\t\tt.Fatalf("cross-project load = %v, want ErrNotFound", err)
\t}
}
'''


# ---------------------------------------------------------------------------
# 迁移操作表：每项是「精确文本 → 精确文本」（命中次数必须一致）
# ---------------------------------------------------------------------------

EDITS = [
    # ---- 根 store：workunit 域从聚合打开面下沉 ----
    {"op": "write", "path": "store/workunit_roots.go", "content": NEW_WORKUNIT_ROOTS},
    {"op": "delete", "path": "store/node_session_store_test.go"},
    {"op": "delete", "path": "store/unit_record_writer_test.go"},
    {"op": "write", "path": "store/workunit_roots_test.go", "content": NEW_WORKUNIT_ROOTS_TEST},
    {
        "op": "edit",
        "path": "store/stores.go",
        "replacements": [
            ('\tstoreworkunit "' + WORKUNIT_PATH + '"\n', "", 1),
            ("\tWorkUnits       *storeworkunit.SessionStore\n", "", 1),
            ("\trouter.workUnits = storeworkunit.NewSessionStore(workunitSessionRoots{router: router})\n", "", 1),
            ("\t\tWorkUnits:       router.workUnits,\n", "", 1),
        ],
    },
    {
        "op": "edit",
        "path": "store/sessionstore.go",
        "replacements": [
            ('\tstoreworkunit "' + WORKUNIT_PATH + '"\n', "", 1),
            ("\tworkUnits           *storeworkunit.SessionStore\n", "", 1),
        ],
    },
    {
        "op": "edit",
        "path": "store/workunit/store_test.go",
        "replacements": [
            (
                "\tif err := (*Writer)(nil).Save(\"project\", \"main\", Record{}); err == nil {\n"
                "\t\tt.Fatal(\"nil writer must fail loudly\")\n"
                "\t}\n"
                "}\n",
                "\tif err := (*Writer)(nil).Save(\"project\", \"main\", Record{}); err == nil {\n"
                "\t\tt.Fatal(\"nil writer must fail loudly\")\n"
                "\t}\n"
                "}\n"
                "\n"
                "// TestWriterWithoutRecorderFailsLoud 钉住「链没装末端（未装配存储）时**显式报错**」：\n"
                "// 记录是恢复用的证据，静默丢掉就是「重启失忆」被当成正常。\n"
                "//\n"
                "// 这条判据原先落在根 `store` 包（store/unit_record_writer_test.go），\n"
                "// 与本包的 TestWriterChainOnlyFillsOwnFacts 重复；M3-1 把唯一实现收敛到领域包后，\n"
                "// 根包那份重复用例已删除（根包不得 import 领域包 store/workunit）。\n"
                "func TestWriterWithoutRecorderFailsLoud(t *testing.T) {\n"
                "\tif err := NewWriter(nil).Save(\"project\", \"main\", Record{NodeID: \"n\", SessionID: \"s\"}); err == nil {\n"
                "\t\tt.Fatal(\"链没装末端时必须报错，不许静默丢记录\")\n"
                "\t}\n"
                "}\n",
                1,
            ),
        ],
    },
    # ---- 组合根：按角色打开 workunit 记录存储 ----
    {
        "op": "edit",
        "path": "boot/sessiondapp/sessiond_assembly.go",
        "replacements": [
            (
                '\tstoresession "github.com/RedHuang-0622/seelex/store/session"\n)\n',
                '\tstoresession "github.com/RedHuang-0622/seelex/store/session"\n' + WORKUNIT_IMPORT_LINE + ")\n",
                1,
            ),
            (
                "\tLiveEvents       *LiveBridge\n"
                "\tTeamworkResetter *HubSessionResetter\n"
                "\tcloseStack       []func()\n"
                "}\n",
                "\tLiveEvents       *LiveBridge\n"
                "\tTeamworkResetter *HubSessionResetter\n"
                "\t// WorkUnits 是子会话记录存储（会话作用域的那一格）。**按角色装配**：只有装配表\n"
                "\t// 声明 AttachSubSessionStore 的角色才打开它；缺席 = 未装配，消费方必须显式报\n"
                "\t// 「未装配」，不许 panic、不许静默当成功。\n"
                "\tWorkUnits  *storeworkunit.SessionStore\n"
                "\tcloseStack []func()\n"
                "}\n",
                1,
            ),
            (
                "\tif table.AttachSubSessionStore {\n"
                "\t\truntime.AttachSubSessionStore(st.WorkUnits)\n"
                "\t}\n",
                "\tif table.AttachSubSessionStore {\n"
                "\t\t// M3-1：workunit 记录存储**按角色打开**（根 store 不再持有它）。\n"
                "\t\tout.WorkUnits = openWorkUnitSessionStore(st)\n"
                "\t\tif out.WorkUnits == nil {\n"
                "\t\t\treturn fail(fmt.Errorf(\"boot: 子会话记录存储未装配（workunit 会话根适配器缺席）\"))\n"
                "\t\t}\n"
                "\t\truntime.AttachSubSessionStore(out.WorkUnits)\n"
                "\t}\n",
                1,
            ),
        ],
    },
    {
        "op": "edit",
        "path": "boot/sessiondapp/runtime.go",
        "replacements": [
            (
                '\tstoresession "github.com/RedHuang-0622/seelex/store/session"\n'
                '\t"github.com/RedHuang-0622/seelex/store/workspace"\n',
                '\tstoresession "github.com/RedHuang-0622/seelex/store/session"\n'
                + WORKUNIT_IMPORT_LINE
                + '\t"github.com/RedHuang-0622/seelex/store/workspace"\n',
                1,
            ),
            (
                "func sessionProjectID(assembly *SessionAssembly) string {\n"
                "\tif assembly == nil || assembly.Store == nil || assembly.Store.Stores == nil ||\n"
                "\t\tassembly.Store.WorkUnits == nil {\n"
                "\t\treturn \"\"\n"
                "\t}\n"
                "\treturn assembly.Store.WorkUnits.ProjectID()\n"
                "}\n",
                "// openWorkUnitSessionStore 按角色需要打开 workunit 会话记录存储。\n"
                "//\n"
                "// 根 store 只提供**会话根适配器**（store.NewWorkUnitSessionRoots），记录存储本体在\n"
                "// store/workunit：组合根在这里把两者接起来。装配表不声明 AttachSubSessionStore 的\n"
                "// 角色不打开（缺席 = 未装配，消费方必须显式报出来，不许静默当成功）。\n"
                "func openWorkUnitSessionStore(st *Store) *storeworkunit.SessionStore {\n"
                "\tif st == nil || st.Stores == nil || st.Router == nil {\n"
                "\t\treturn nil\n"
                "\t}\n"
                "\treturn storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(st.Router))\n"
                "}\n"
                "\n"
                "// sessionProjectID 返回本进程的项目键：Router 的 active workspace（未绑定时为空）。\n"
                "//\n"
                "// 口径与 workunit 会话根适配器完全一致（同一个 Router.Workspace()），但**不经过**\n"
                "// workunit 存储——那条存储按角色装配，未装配的角色仍然要有项目键。\n"
                "func sessionProjectID(assembly *SessionAssembly) string {\n"
                "\tif assembly == nil || assembly.Store == nil || assembly.Store.Stores == nil ||\n"
                "\t\tassembly.Store.Router == nil {\n"
                "\t\treturn \"\"\n"
                "\t}\n"
                "\treturn assembly.Store.Router.Workspace()\n"
                "}\n",
                1,
            ),
        ],
    },
    {
        "op": "edit",
        "path": "boot/sessiondapp/sessiond.go",
        "replacements": [
            ("（`assembly.Store.WorkUnits`）", "（`assembly.WorkUnits`）", 1),
            ("\tledger := assembly.Store.WorkUnits\n", "\tledger := assembly.WorkUnits\n", 1),
        ],
    },
    {
        "op": "edit",
        "path": "boot/sessiondapp/sessiond_record.go",
        "replacements": [
            (
                "\tledger := assembly.Store.WorkUnits\n"
                "\tif ledger == nil {\n"
                "\t\treturn nil\n"
                "\t}\n",
                "\tledger := assembly.WorkUnits\n"
                "\tif ledger == nil {\n"
                "\t\t_, _ = fmt.Fprintf(a.opts.ErrOut,\n"
                "\t\t\t\"[sessiond] 子会话记录未写：workunit 记录存储未装配（装配表未声明 AttachSubSessionStore）\\n\")\n"
                "\t\treturn nil\n"
                "\t}\n",
                1,
            ),
        ],
    },
    # ---- 消费方：机械迁移到新构造器 ----
    {
        "op": "edit",
        "path": "boot/sessiondapp/sessiond_teammate_workspace_test.go",
        "replacements": [
            ("assembly.Store.WorkUnits.ProjectID()", "assembly.WorkUnits.ProjectID()", 1),
        ],
    },
    {
        "op": "edit",
        "path": "boot/sessiondapp/sessiond_record_test.go",
        "replacements": [
            (
                "\trig := &recordRig{\n"
                "\t\tt: t, storePath: storePath, dataRoot: dataRoot,\n"
                "\t\tledger: store.WorkUnits, parent: parent, log: log,\n"
                "\t}\n"
                "\trig.app = app\n"
                "\trig.record = app.attachSubsessionRecord(&SessionAssembly{Store: store})\n",
                "\t// 装配产物自带那一格会话记录存储（M3-1：根 store 不再持有它，由组合根\n"
                "\t// 按角色打开）——手工搭的装配必须照样把它交进来。\n"
                "\tledger := openWorkUnitSessionStore(store)\n"
                "\trig := &recordRig{\n"
                "\t\tt: t, storePath: storePath, dataRoot: dataRoot,\n"
                "\t\tledger: ledger, parent: parent, log: log,\n"
                "\t}\n"
                "\trig.app = app\n"
                "\trig.record = app.attachSubsessionRecord(&SessionAssembly{Store: store, WorkUnits: ledger})\n",
                1,
            ),
        ],
    },
    {
        "op": "edit",
        "path": "boot/sessiondapp/integration/sessiond_task_test.go",
        "replacements": [
            (
                "WorkUnits: stores.WorkUnits,",
                "WorkUnits: storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(stores.Router)),",
                1,
            ),
        ],
    },
    {
        "op": "edit",
        "path": "test/subsession_result_acceptance_test.go",
        "replacements": [
            ("WorkUnits: stores.WorkUnits,", "WorkUnits: m4WorkUnitLedger(stores),", 2),
            (
                "func (r *m4ResultRig) loadDisk(subID string) (storeworkunit.Record, error) {\n"
                "\treturn r.stores.WorkUnits.Load(r.stores.WorkUnits.ProjectID(), r.parentUPID.SessionID, subID)\n"
                "}\n",
                "func (r *m4ResultRig) loadDisk(subID string) (storeworkunit.Record, error) {\n"
                "\tledger := r.workUnitLedger()\n"
                "\treturn ledger.Load(ledger.ProjectID(), r.parentUPID.SessionID, subID)\n"
                "}\n"
                "\n"
                "// workUnitLedger 是父侧读结果的那一格：根 store 的会话根适配器 + store/workunit\n"
                "// 的记录存储（与生产装配同一形状：组合根按角色打开同一棵树）。\n"
                "func (r *m4ResultRig) workUnitLedger() *storeworkunit.SessionStore {\n"
                "\treturn m4WorkUnitLedger(r.stores)\n"
                "}\n",
                1,
            ),
            (
                "\tt.Cleanup(func() { _ = stores.Close() })\n"
                "\treturn stores\n"
                "}\n",
                "\tt.Cleanup(func() { _ = stores.Close() })\n"
                "\treturn stores\n"
                "}\n"
                "\n"
                "// m4WorkUnitLedger 按生产组合根的同一路径打开父侧读结果的那一格：\n"
                "// 根 store 的会话根适配器 + store/workunit 的记录存储（M3-1 之后根包不再持有它）。\n"
                "func m4WorkUnitLedger(stores *store.Stores) *storeworkunit.SessionStore {\n"
                "\treturn storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(stores.Router))\n"
                "}\n",
                1,
            ),
            (
                "reread, loadErr := fresh.WorkUnits.Load(fresh.WorkUnits.ProjectID(), r.parentUPID.SessionID, subID)",
                "freshLedger := m4WorkUnitLedger(fresh)\n"
                "\treread, loadErr := freshLedger.Load(freshLedger.ProjectID(), r.parentUPID.SessionID, subID)",
                1,
            ),
            (
                "disk, loadErr := stores.WorkUnits.Load(stores.WorkUnits.ProjectID(), rig.parentUPID.SessionID, subID)",
                "ledger := m4WorkUnitLedger(stores)\n"
                "\tdisk, loadErr := ledger.Load(ledger.ProjectID(), rig.parentUPID.SessionID, subID)",
                1,
            ),
            (
                "reread, rereadErr := fresh.WorkUnits.Load(fresh.WorkUnits.ProjectID(), rig.parentUPID.SessionID, subID)",
                "freshLedger := m4WorkUnitLedger(fresh)\n"
                "\treread, rereadErr := freshLedger.Load(freshLedger.ProjectID(), rig.parentUPID.SessionID, subID)",
                1,
            ),
        ],
    },
    {
        "op": "edit",
        "path": "test/tool_full_chain_test.go",
        "replacements": [
            (
                '\t"github.com/RedHuang-0622/seelex/store"\n',
                '\t"github.com/RedHuang-0622/seelex/store"\n' + WORKUNIT_IMPORT_LINE,
                1,
            ),
            (
                "runtimeBridge.AttachSubSessionStore(store.NewWorkUnitSessionStore(st.Router))",
                "runtimeBridge.AttachSubSessionStore(storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(st.Router)))",
                1,
            ),
        ],
    },
    {
        "op": "edit",
        "path": "test/teamwork_worktree_lifecycle_test.go",
        "replacements": [
            (
                "nodeStore := store.NewWorkUnitSessionStore(smoke.harness.st)",
                "nodeStore := storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(smoke.harness.st))",
                1,
            ),
        ],
    },
    {
        "op": "edit",
        "path": "test/session_switch_wallclock_bench_test.go",
        "replacements": [
            (
                '\tstorepkg "github.com/RedHuang-0622/seelex/store"\n',
                '\tstorepkg "github.com/RedHuang-0622/seelex/store"\n' + WORKUNIT_IMPORT_LINE,
                1,
            ),
            (
                "unitStore := storepkg.NewWorkUnitSessionStore(setup.harness.st)",
                "unitStore := storeworkunit.NewSessionStore(storepkg.NewWorkUnitSessionRoots(setup.harness.st))",
                1,
            ),
        ],
    },
    {
        "op": "edit",
        "path": "backend/multiagent/subagent/subagent_persist_test.go",
        "replacements": [
            (
                "return store.NewWorkUnitSessionStore(router)",
                "return storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(router))",
                1,
            ),
        ],
    },
    {
        "op": "edit",
        "path": "backend/engine/assemble/workunit_team_test.go",
        "replacements": [
            (
                "nodeStore := store.NewWorkUnitSessionStore(router)",
                "nodeStore := storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(router))",
                1,
            ),
        ],
    },
    {
        "op": "edit",
        "path": "backend/engine/assemble/workunit_team_records_history_test.go",
        "replacements": [
            (
                '\t"github.com/RedHuang-0622/seelex/store"\n)',
                '\t"github.com/RedHuang-0622/seelex/store"\n' + WORKUNIT_IMPORT_LINE + ")",
                1,
            ),
            (
                "nodes := store.NewWorkUnitSessionStore(router)",
                "nodes := storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(router))",
                1,
            ),
        ],
    },
    {
        "op": "edit",
        "path": "backend/engine/assemble/workunit_single_path_test.go",
        "replacements": [
            (
                '\t"github.com/RedHuang-0622/seelex/store"\n)',
                '\t"github.com/RedHuang-0622/seelex/store"\n' + WORKUNIT_IMPORT_LINE + ")",
                1,
            ),
            (
                "nodeRuntime.AttachSubSessionStore(store.NewWorkUnitSessionStore(nodeRouter))",
                "nodeRuntime.AttachSubSessionStore(storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(nodeRouter)))",
                1,
            ),
        ],
    },
    {
        "op": "edit",
        "path": "backend/engine/assemble/workunit_node_test.go",
        "replacements": [
            (
                "st := store.NewWorkUnitSessionStore(router)",
                "st := storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(router))",
                1,
            ),
        ],
    },
    {
        "op": "edit",
        "path": "backend/engine/assemble/subagent_main_id_drift_repro_test.go",
        "replacements": [
            (
                "nodeStore := store.NewWorkUnitSessionStore(router)",
                "nodeStore := storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(router))",
                1,
            ),
        ],
    },
    {
        "op": "edit",
        "path": "backend/engine/assemble/runtime_unit_record_identity_test.go",
        "replacements": [
            (
                "nodeStore = store.NewWorkUnitSessionStore(router)",
                "nodeStore = storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(router))",
                1,
            ),
            (
                "nodeStore := store.NewWorkUnitSessionStore(router)",
                "nodeStore := storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(router))",
                1,
            ),
        ],
    },
    {
        "op": "edit",
        "path": "backend/engine/assemble/runtime_teamwork_scene_test.go",
        "replacements": [
            (
                '\tstoreteamwork "github.com/RedHuang-0622/seelex/store/teamwork"\n)',
                '\tstoreteamwork "github.com/RedHuang-0622/seelex/store/teamwork"\n' + WORKUNIT_IMPORT_LINE + ")",
                1,
            ),
            (
                "nodeStore := store.NewWorkUnitSessionStore(router)",
                "nodeStore := storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(router))",
                1,
            ),
        ],
    },
    {
        "op": "edit",
        "path": "backend/engine/assemble/runtime_subagent_resume_test.go",
        "replacements": [
            (
                "nodeStore := store.NewWorkUnitSessionStore(router)",
                "nodeStore := storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(router))",
                1,
            ),
        ],
    },
    {
        "op": "edit",
        "path": "backend/engine/assemble/runtime_subagent_recovery_test.go",
        "replacements": [
            (
                '\t"github.com/RedHuang-0622/seelex/store"\n)',
                '\t"github.com/RedHuang-0622/seelex/store"\n' + WORKUNIT_IMPORT_LINE + ")",
                1,
            ),
            (
                "nodeStore := store.NewWorkUnitSessionStore(router)",
                "nodeStore := storeworkunit.NewSessionStore(store.NewWorkUnitSessionRoots(router))",
                1,
            ),
        ],
    },
    # ---- 门禁：构造器改名同步（判据不放宽）----
    {
        "op": "edit",
        "path": "e2e/store_ddd_role_workunit_ownership_gate_test.go",
        "replacements": [
            (
                'assertContains("store/workunit_roots.go", rootRoots, "WithSessionRoot", "NewWorkUnitSessionStore")',
                'assertContains("store/workunit_roots.go", rootRoots, "WithSessionRoot", "NewWorkUnitSessionRoots")',
                1,
            ),
        ],
    },
    # ---- 文档：模块 README 与兼容台账同步（旧面 → 新面）----
    {
        "op": "edit",
        "path": "store/README.md",
        "replacements": [
            ("ToolRecord、WorkUnits、Media）", "ToolRecord、Media）", 1),
            (
                "显式项目作用域，不改变 Router 的 active write scope。`Stores.WorkUnits` 是生产入口；\n"
                "根包只保留 `workunit_roots.go` 的会话根解析适配器。\n",
                "显式项目作用域，不改变 Router 的 active write scope。**M3-1 起根包不再持有它**：\n"
                "根 `store` 只保留 `workunit_roots.go` 的会话根解析适配器\n"
                "（`store.NewWorkUnitSessionRoots`），记录存储由组合根按角色打开\n"
                "（`boot/sessiondapp` 的 `openWorkUnitSessionStore` → `workunit.NewSessionStore`）。\n",
                1,
            ),
        ],
    },
    {
        "op": "edit",
        "path": "store/workunit/README.md",
        "replacements": [
            (
                "主要调用方是 `Stores.WorkUnits`、`backend/multiagent/subagent`、\n"
                "`backend/workunit` 与装配层恢复链。\n",
                "主要调用方是组合根（`boot/sessiondapp` 按角色打开）、`backend/multiagent/subagent`、\n"
                "`backend/workunit` 与装配层恢复链。\n",
                1,
            ),
            (
                "go test ./store -run 'NodeSession|Subagent|UnitRecord' -count=1",
                "go test ./store -run 'WorkUnitSessionRoots|WorkUnitSessionStore' -count=1",
                1,
            ),
        ],
    },
    {
        "op": "edit",
        "path": "store/README-storage.md",
        "replacements": [
            (
                "### workunit_roots.go\n"
                "\n"
                "- `func (roots workunitSessionRoots) CurrentProjectID() string`\n"
                "- `func (roots workunitSessionRoots) WithSessionRoot(projectID, sessionID string, fn func(root string) error) error`\n"
                "- `func NewWorkUnitSessionStore(router *Router) *storeworkunit.SessionStore` — NewWorkUnitSessionStore 构造绑定 Router 的 WorkUnit 会话记录入口。\n",
                "### workunit_roots.go\n"
                "\n"
                "- `func (roots WorkUnitSessionRoots) CurrentProjectID() string` — CurrentProjectID 返回解析器当前的稳定项目键（未装配时为空）。\n"
                "- `func (roots WorkUnitSessionRoots) WithSessionRoot(projectID, sessionID string, fn func(root string) error) error` — WithSessionRoot 在显式项目/主会话作用域下解析主会话存储根并交给调用方。\n"
                "- `func NewWorkUnitSessionRoots(router *Router) WorkUnitSessionRoots` — NewWorkUnitSessionRoots 构造绑定 Router 的 WorkUnit 会话根适配器。\n"
                "\n"
                "### workunit_roots_test.go\n"
                "\n"
                "- `func newWorkUnitRootsFixture(t *testing.T) (*store.Router, string)` — newWorkUnitRootsFixture 打开一个指向临时数据根的 Router，并返回它的存储根。\n"
                "- `func workUnitSessionStore(router *store.Router) *storeworkunit.SessionStore` — workUnitSessionStore 按生产组合根的同一路径构造记录存储（根适配器 + 领域包）。\n"
                "- `func workUnitTestMessages(count int, role string) []types.Message` — workUnitTestMessages 造 n 条测试消息（根包同款夹具在 package store 内，包外不可见）。\n"
                "- `func TestWorkUnitSessionRootsResolvesSessionDir(t *testing.T)` — TestWorkUnitSessionRootsResolvesSessionDir 钉住适配器的路径口径：\n"
                "- `func TestWorkUnitSessionRootsCurrentProjectID(t *testing.T)` — TestWorkUnitSessionRootsCurrentProjectID 钉住项目键口径：适配器返回 Router 的\n"
                "- `func TestWorkUnitSessionRootsWithoutRouterFailsLoud(t *testing.T)` — TestWorkUnitSessionRootsWithoutRouterFailsLoud 未装配时必须显式报错，不许静默成功。\n"
                "- `func TestWorkUnitSessionStoreRoundTrip(t *testing.T)` — TestWorkUnitSessionStoreRoundTrip 钉住「根适配器 + 记录存储」的组合面：\n"
                "- `func TestWorkUnitSessionStoreListFromMainIndex(t *testing.T)` — TestWorkUnitSessionStoreListFromMainIndex 验证从主会话索引直接列举全部子会话。\n"
                "- `func TestWorkUnitSessionStoreMissingAndDelete(t *testing.T)` — TestWorkUnitSessionStoreMissingAndDelete 验证缺失语义与删除。\n"
                "- `func TestWorkUnitSessionStoreProjectIsolation(t *testing.T)` — TestWorkUnitSessionStoreProjectIsolation 验证跨项目隔离。\n",
                1,
            ),
        ],
    },
    {
        "op": "edit",
        "path": "store/README-misc.md",
        "replacements": [
            (
                "### node_session_store_test.go\n"
                "\n"
                "- `func TestNodeSessionStoreRoundTrip(t *testing.T)` — TestNodeSessionStoreRoundTrip 验证子代理会话记录按\n"
                "- `func TestNodeSessionStoreListFromMainIndex(t *testing.T)` — TestNodeSessionStoreListFromMainIndex 验证从主会话索引直接列举全部子会话。\n"
                "- `func TestNodeSessionStoreMissingAndDelete(t *testing.T)` — TestNodeSessionStoreMissingAndDelete 验证缺失语义与删除。\n"
                "- `func TestNodeSessionStoreProjectIsolation(t *testing.T)` — TestNodeSessionStoreProjectIsolation 验证跨项目隔离。\n"
                "- `func routerConfigPath(t *testing.T, router *Router) string` — routerConfigPath 返回测试 Router 的 JSON 存储根目录（sessions-json）。\n"
                "\n",
                "",
                1,
            ),
            (
                "### unit_record_writer_test.go\n"
                "\n"
                "- `func newUnitRecordWriterFixture(t *testing.T) (*storeworkunit.SessionStore, *storeworkunit.Writer)`\n"
                "- `func TestUnitRecordWriterChainFillsWithoutClobbering(t *testing.T)`\n"
                "- `func TestUnitRecordWriterWithoutStoreFailsLoud(t *testing.T)` — TestUnitRecordWriterWithoutStoreFailsLoud —— 链没装末端（未装配存储）时**显式报错**：\n"
                "\n",
                "",
                1,
            ),
        ],
    },
    {
        "op": "edit",
        "path": "docs/2026-10-27-store-ddd-split/compat-ledger.md",
        "replacements": [
            (
                "| `store.NodeSessionStore` + 根 workunit 类型 alias | `Stores.WorkUnits` / `workunit.SessionStore` | Assembly、Subagent、WorkUnit | 根 wrapper 已删除 | WorkUnit compile assertions + role/workunit gate |",
                "| `store.NodeSessionStore` + 根 workunit 类型 alias | `Stores.WorkUnits` / `workunit.SessionStore` | Assembly、Subagent、WorkUnit | 根 wrapper 已删除；`Stores.WorkUnits` 随 M3-1 一并下沉 | WorkUnit compile assertions + role/workunit gate |",
                1,
            ),
            (
                "| 根 workunit 会话根适配器 | `store/workunit.SessionStore` + `Stores.WorkUnits` | Session engine 下沉后直接提供根路径端口 | 恢复 `workunit_roots.go` |",
                "| 根 workunit 会话根适配器 | `store/workunit.SessionStore` + `Stores.WorkUnits` | Session engine 下沉后直接提供根路径端口 | 恢复 `workunit_roots.go` |\n"
                "| 根 workunit 构造器 `NewWorkUnitSessionStore` + `Stores.WorkUnits` 字段（M3-1，2026-12-06） | `store.NewWorkUnitSessionRoots`（只返回路径适配器）+ `workunit.NewSessionStore`（记录存储本体） | 组合根按角色打开：`boot/sessiondapp` 的 `openWorkUnitSessionStore`；其余消费方直接构造 | 恢复 `store/workunit_roots.go` 的旧构造器、`Stores.WorkUnits` 与 `Router.workUnits` 字段 |",
                1,
            ),
        ],
    },
    {
        "op": "edit",
        "path": "store/session_context_scope_drift_repro_test.go",
        "replacements": [
            (
                "func pathExists(path string) bool {\n"
                "\t_, err := os.Stat(path)\n"
                "\treturn err == nil\n"
                "}\n",
                "func pathExists(path string) bool {\n"
                "\t_, err := os.Stat(path)\n"
                "\treturn err == nil\n"
                "}\n"
                "\n"
                "// routerConfigPath 返回测试 Router 的 JSON 存储根目录（sessions-json）。\n"
                "//\n"
                "// 它原先住在 store/node_session_store_test.go；M3-1 删掉那份用例（根包测试\n"
                "// 不得 import 领域包 store/workunit）后，本文件是它唯一的调用方，夹具随之归位。\n"
                "func routerConfigPath(t *testing.T, router *Router) string {\n"
                "\tt.Helper()\n"
                "\trepository, ok := router.repository.(*jsonRepository)\n"
                "\tif !ok {\n"
                "\t\tt.Fatal(\"test router must use JSON backend\")\n"
                "\t}\n"
                "\treturn repository.root\n"
                "}\n",
                1,
            ),
        ],
    },
]


# ---------------------------------------------------------------------------
# 工具
# ---------------------------------------------------------------------------


def digest_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def git(worktree: Path, *args: str) -> str:
    return subprocess.check_output(["git", *args], cwd=worktree, text=True).strip()


def replace_exact(text: str, old: str, new: str, expected: int, path: str) -> str:
    found = text.count(old)
    if found != expected:
        raise SystemExit(
            "%s: 期望命中 %d 次，实际 %d 次\n--- 锚点 ---\n%s" % (path, expected, found, old)
        )
    return text.replace(old, new)


def write_atomic(path: Path, data: bytes) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_name(path.name + ".m3workunit.tmp")
    tmp.write_bytes(data)
    os.replace(tmp, path)


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--manifest", required=True)
    parser.add_argument("--checkpoint", required=True)
    parser.add_argument("--worktree", required=True)
    parser.add_argument("--branch", required=True)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--dry-run", action="store_true")
    mode.add_argument("--apply", action="store_true")
    mode.add_argument("--rollback")
    args = parser.parse_args()

    worktree = Path(args.worktree).resolve()
    if not worktree.is_dir():
        raise SystemExit("worktree 不存在: %s" % worktree)
    root = Path(git(worktree, "rev-parse", "--show-toplevel")).resolve()
    branch = git(worktree, "branch", "--show-current")
    head = git(worktree, "rev-parse", "HEAD")
    if root != worktree:
        raise SystemExit("当前目录不是专用 worktree: %s != %s" % (root, worktree))
    if branch != args.branch or not branch.startswith("codex/store-ddd-"):
        raise SystemExit("分支不符: %s != %s（必须以 codex/store-ddd- 开头）" % (branch, args.branch))
    if head != args.checkpoint:
        raise SystemExit("HEAD 与 checkpoint 不一致: %s != %s" % (head, args.checkpoint))

    manifest = json.loads((worktree / args.manifest).read_text(encoding="utf-8"))
    if manifest["execution"]["worktree_branch"] != args.branch:
        raise SystemExit("清单登记的分支与 --branch 不一致")
    base_commit = manifest["execution"]["base_commit"]
    parents = git(worktree, "rev-list", "--parents", "-n", "1", args.checkpoint).split()[1:]
    if base_commit not in parents:
        raise SystemExit(
            "checkpoint 的父提交不是清单登记的 base_commit: %s（父=%s）" % (base_commit, parents)
        )

    manifest_paths = {entry["path"]: entry for entry in manifest["files"]}

    # --- 回滚：按 journal 恢复 ---
    if args.rollback:
        journal = json.loads(Path(args.rollback).read_text(encoding="utf-8"))
        for entry in journal["files"]:
            target = worktree / entry["path"]
            if entry["existed"]:
                write_atomic(target, bytes.fromhex(entry["before_hex"]))
            elif target.exists():
                target.unlink()
        print("已回滚 %d 个文件（journal: %s）" % (len(journal["files"]), args.rollback))
        return 0

    # --- 校验：清单外文件 / 文件哈希 ---
    for edit in EDITS:
        if edit["path"] not in manifest_paths:
            raise SystemExit("脚本要改的文件不在清单里: %s" % edit["path"])
    for path, entry in manifest_paths.items():
        target = worktree / path
        if entry.get("action") == "add":
            if target.exists():
                raise SystemExit("清单声明为新增，但文件已存在: %s" % path)
            continue
        if not target.exists():
            raise SystemExit("清单目标不存在: %s" % path)
        actual = digest_bytes(target.read_bytes())
        if actual != entry["sha256"]:
            raise SystemExit(
                "清单已过期（哈希不符）: %s\n  清单=%s\n  实际=%s" % (path, entry["sha256"], actual)
            )

    # --- 计算全部改动到内存 ---
    planned = []
    for edit in EDITS:
        path = edit["path"]
        target = worktree / path
        if edit["op"] == "delete":
            planned.append((path, "delete", None))
            continue
        if edit["op"] == "write":
            content = edit["content"].encode("utf-8")
        else:
            text = target.read_text(encoding="utf-8")
            for old, new, expected in edit["replacements"]:
                text = replace_exact(text, old, new, expected, path)
            content = text.encode("utf-8")
        planned.append((path, "write", content))

    print("迁移计划（%d 个文件）:" % len(planned))
    for path, op, content in planned:
        target = worktree / path
        before = len(target.read_bytes()) if target.exists() else 0
        after = 0 if content is None else len(content)
        print("  %-6s %s  %d -> %d bytes" % (op, path, before, after))
    if args.dry_run:
        print("dry-run：未写任何文件")
        return 0

    # --- apply：先备份，再统一写入 ---
    journal_files = []
    backups = {}
    for path, _op, _content in planned:
        target = worktree / path
        if target.exists():
            data = target.read_bytes()
            backups[path] = data
            journal_files.append({"path": path, "existed": True, "before_hex": data.hex()})
        else:
            backups[path] = None
            journal_files.append({"path": path, "existed": False, "before_hex": ""})

    journal = {
        "worktree": str(worktree),
        "branch": branch,
        "checkpoint": args.checkpoint,
        "manifest": args.manifest,
        "started_at": datetime.now(timezone.utc).isoformat(),
        "files": journal_files,
        "status": "in_progress",
    }
    journal_path = Path(tempfile.gettempdir()) / ("seelex-store-ddd-M3-1-%d.json" % os.getpid())
    journal_path.write_text(json.dumps(journal), encoding="utf-8")

    try:
        for path, op, content in planned:
            target = worktree / path
            if op == "delete":
                if target.exists():
                    target.unlink()
                continue
            write_atomic(target, content)
        changed_go = [
            str(worktree / path)
            for path, op, content in planned
            if op == "write" and path.endswith(".go")
        ]
        if changed_go:
            subprocess.run(["gofmt", "-w"] + changed_go, cwd=worktree, check=True)
    except Exception as exc:  # 失败必须恢复现场
        for path, data in backups.items():
            target = worktree / path
            if data is None:
                if target.exists():
                    target.unlink()
            else:
                write_atomic(target, data)
        for path, data in backups.items():
            target = worktree / path
            if data is None:
                if target.exists():
                    raise SystemExit("恢复失败（文件仍在）: %s" % path)
                continue
            if digest_bytes(target.read_bytes()) != digest_bytes(data):
                raise SystemExit("恢复失败（哈希不符）: %s" % path)
        journal["status"] = "failed"
        journal["failure"] = str(exc)
        journal_path.write_text(json.dumps(journal), encoding="utf-8")
        print("apply 失败并已恢复: %s" % exc)
        print("journal: %s" % journal_path)
        return 1

    journal["status"] = "applied"
    journal["finished_at"] = datetime.now(timezone.utc).isoformat()
    journal_path.write_text(json.dumps(journal), encoding="utf-8")
    print("已应用 %d 个文件" % len(planned))
    print("journal: %s" % journal_path)
    return 0


if __name__ == "__main__":
    sys.exit(main())
