package boot

// hubclient_observe_filter_test.go — W9 判据：观察者订阅范围必须真的过界。
//
// 症状（W9 修）：`driver/hubclient` 把 `session_ids` / `project_root` 发在
// `observer.register` 的**顶层**，而板侧的参数形状里只有 `filter` 那一格
// （`application/hub/server/push.go` 的 `observerRegisterParams`）——多出来的
// 顶层字段被静默忽略。两个后果：
//
//  1. `board.state.frontends[].session_ids` **恒空**：运维读面上看不出"这个窗口
//     订了哪些会话"；
//  2. 板子按"filter 为空 = 全部会话"判（`ObservationFilter.Matches`），于是
//     驱动侧传进来的会话范围**从未生效**，收到的是全板所有会话的帧。
//
// 判据分两条，缺一不可（只看状态投影会漏第 2 条：投影对了也可能仍在推别人的帧）：
//
//	(a) 投影：注册后 `board.state.frontends[]` 那一行的 `session_ids` 等于请求值；
//	(b) 行为：另一个会话的事件**不投递**，请求范围内的会话事件照旧投递。
//
// 依赖方向：本用例走 `DialDriver`（生产唯一拨号点）+ `client.Observe`（生产唯一
// 注册点），**不手搓 observer.register 帧**——手搓帧正是这个 bug 一直没被抓住的
// 原因：板侧用例一直自己发 `filter`，而驱动侧发的是顶层字段，两边各自都"对"。

import (
	"context"
	"io"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// boardStateWithFrontends 是只取 frontends 那一段的 board.state 投影。
type boardStateWithFrontends struct {
	Frontends []contracthub.FrontendEntry `json:"frontends"`
}

func readBoardFrontends(t *testing.T, stateDir string) []contracthub.FrontendEntry {
	t.Helper()
	writer, reader, _, closeConn := dialTestHub(t, stateDir)
	defer closeConn()
	frame, err := contracthub.NewRequestFrame("c-frontends", contracthub.MethodBoardState, map[string]any{})
	if err != nil {
		t.Fatalf("构造 board.state: %v", err)
	}
	reply := writeAndRead(t, writer, reader, frame)
	var state boardStateWithFrontends
	if err := reply.DecodeResult(&state); err != nil {
		t.Fatalf("解 board.state: %v", err)
	}
	return state.Frontends
}

// drainUntilSynced 把注册后的前导帧（synced，可能夹 replay）读掉。
func drainUntilSynced(t *testing.T, pushes <-chan port.Push) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case push, ok := <-pushes:
			if !ok {
				t.Fatalf("推送通道在 synced 之前就关了")
			}
			if push.Method == port.PushSynced {
				return
			}
		case <-deadline:
			t.Fatalf("5s 内没等到 synced 帧")
		}
	}
}

// TestObserveRegistrationCarriesSessionFilter —— 判据 (a)+(b)：订阅范围必须过界。
func TestObserveRegistrationCarriesSessionFilter(t *testing.T) {
	stateDir := t.TempDir()
	app, _ := startTestHub(t, testHubOptions(t, stateDir, nil))

	const wanted, other = "sess-wanted", "sess-other"
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client, err := DialDriver(ctx, DriverDialOptions{
		StateDir: stateDir, DriverID: "w9-probe", Kind: "tui", Out: io.Discard,
	})
	if err != nil {
		t.Fatalf("DialDriver: %v", err)
	}
	defer client.Close()
	pushes, err := client.Observe(ctx, port.ObservationOptions{
		ObserverID: "w9-probe", DriverID: "w9-probe", Kind: "tui",
		SessionIDs: []string{wanted}, QueueCap: 16,
	})
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	drainUntilSynced(t, pushes)

	// (a) 投影：frontends[] 里那一行必须带着请求的会话范围。
	frontends := readBoardFrontends(t, stateDir)
	var found *contracthub.FrontendEntry
	for index := range frontends {
		if frontends[index].ObserverID == "w9-probe" {
			found = &frontends[index]
			break
		}
	}
	if found == nil {
		t.Fatalf("board.state.frontends[] 里没有 observer=w9-probe：%+v", frontends)
	}
	if len(found.SessionIDs) != 1 || found.SessionIDs[0] != wanted {
		t.Fatalf("frontends[].session_ids=%v want [%s]（顶层 session_ids 会被板子静默忽略——W9 就是这条）",
			found.SessionIDs, wanted)
	}

	// (b) 行为：范围外的事件不投递，范围内照旧投递。
	if _, err := app.Push().Publish(context.Background(), apphub.Event{
		SessionID: other, Kind: apphub.PushKindEvent, Payload: []byte(`{"text":"别人的会话"}`),
	}); err != nil {
		t.Fatalf("Publish(other): %v", err)
	}
	if _, err := app.Push().Publish(context.Background(), apphub.Event{
		SessionID: wanted, Kind: apphub.PushKindEvent, Payload: []byte(`{"text":"我的会话"}`),
	}); err != nil {
		t.Fatalf("Publish(wanted): %v", err)
	}
	// 第一条到达的 event 必须是 wanted 那条：other 若被投递，这里会先看到它。
	deadline := time.After(5 * time.Second)
	for {
		select {
		case push, ok := <-pushes:
			if !ok {
				t.Fatalf("推送通道被关闭，没等到 %s 的事件", wanted)
			}
			if !push.IsEvent() {
				continue
			}
			if push.SessionID == other {
				t.Fatalf("收到范围外会话 %q 的事件：filter 没有生效", other)
			}
			if push.SessionID != wanted {
				t.Fatalf("收到意外会话 %q 的事件", push.SessionID)
			}
			return
		case <-deadline:
			t.Fatalf("5s 内没收到 %s 的事件（过滤过严或推送没起）", wanted)
		}
	}
}

func TestUnobserveAllowsReRegisterWithNewFilter(t *testing.T) {
	stateDir := t.TempDir()
	app, _ := startTestHub(t, testHubOptions(t, stateDir, nil))

	const first, second = "sess-first", "sess-second"
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client, err := DialDriver(ctx, DriverDialOptions{
		StateDir: stateDir, DriverID: "gui-resubscribe", Kind: "gui", Out: io.Discard,
	})
	if err != nil {
		t.Fatalf("DialDriver: %v", err)
	}
	defer client.Close()

	pushes, err := client.Observe(ctx, port.ObservationOptions{
		ObserverID: "seelex-gui", DriverID: "seelex-gui", Kind: "gui",
		SessionIDs: []string{first}, QueueCap: 16,
	})
	if err != nil {
		t.Fatalf("第一次 Observe: %v", err)
	}
	drainUntilSynced(t, pushes)
	if err := client.Unobserve(ctx); err != nil {
		t.Fatalf("Unobserve: %v", err)
	}
	pushes, err = client.Observe(ctx, port.ObservationOptions{
		ObserverID: "seelex-gui", DriverID: "seelex-gui", Kind: "gui",
		SessionIDs: []string{second}, QueueCap: 16,
	})
	if err != nil {
		t.Fatalf("切换 filter 后 Observe 被拒绝：%v", err)
	}
	drainUntilSynced(t, pushes)

	frontends := readBoardFrontends(t, stateDir)
	var found *contracthub.FrontendEntry
	for index := range frontends {
		if frontends[index].ObserverID == "seelex-gui" {
			found = &frontends[index]
			break
		}
	}
	if found == nil {
		t.Fatalf("board.state.frontends[] 丢了重新注册的 GUI：%+v", frontends)
	}
	if len(found.SessionIDs) != 1 || found.SessionIDs[0] != second {
		t.Fatalf("重新注册后的 session_ids=%v want [%s]", found.SessionIDs, second)
	}

	// 旧 filter 已作废，新 filter 必须真的接收事件。
	if _, err := app.Push().Publish(context.Background(), apphub.Event{
		SessionID: first, Kind: apphub.PushKindEvent, Payload: []byte(`{"text":"old"}`),
	}); err != nil {
		t.Fatalf("Publish(first): %v", err)
	}
	if _, err := app.Push().Publish(context.Background(), apphub.Event{
		SessionID: second, Kind: apphub.PushKindEvent, Payload: []byte(`{"text":"new"}`),
	}); err != nil {
		t.Fatalf("Publish(second): %v", err)
	}
	deadline := time.After(5 * time.Second)
	for {
		select {
		case push, ok := <-pushes:
			if !ok {
				t.Fatalf("推送通道被关闭")
			}
			if !push.IsEvent() {
				continue
			}
			if push.SessionID != second {
				t.Fatalf("重新注册后仍收到旧 filter 的会话 %q", push.SessionID)
			}
			return
		case <-deadline:
			t.Fatalf("新 filter 没有收到 %s 的事件", second)
		}
	}
}
