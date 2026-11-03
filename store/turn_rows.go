package store

// turn_rows.go — 宿主直跑回合的会话行**写路径**（wi-m5-session-rows）。
//
// 行语义在领域包（`store/session/turn_rows.go`：角色/类别/消息定位键/token 记账/
// 提交凭据）；本文件只做三件薄事：按发布点续 seq、在 messageMu 内提交、以及
// "这一轮是否已经落过"的有界探针。三者都是**自由函数**——M10 的上帝类型 ratchet
// 只许收缩，新能力不进 `Router` / `jsonRepository` / `storeEngine` 的方法集。
//
// 为什么必须由根适配层做：seq 续号要读发布点（`metadata/message.json` 的 head），
// 而 head 的读写与分片发布是根适配层独占的实现，领域包拿不到。

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"

	storesession "github.com/RedHuang-0622/seelex/store/session"
)

// turnRowsProbeWindow 是幂等探针的尾部窗口行数（一轮 2 行；8 行足够覆盖
// "同一轮被重投时中间又夹了一次别的写"的常见情形，不必打开整段历史）。
const turnRowsProbeWindow = 8

// AppendTurnConversation 把一次宿主回合投影成 message 事件行并原子发布 head。
// 返回实际写入的行数（同一回合重复调用 = 0 行）。
//
// projectID 为空 = 落默认项目格（"未关联会话"）；调用方有会话绑定时应显式给出，
// 否则同一会话会多出一份幽灵目录（侧栏出现一行点不开的东西）。
func AppendTurnConversation(router *Router, projectID string, turn storesession.TurnConversation) (int, error) {
	if router == nil {
		return 0, errors.New("session storage: turn rows need a router")
	}
	if err := turn.Validate(); err != nil {
		return 0, err
	}
	written := 0
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		concrete, ok := repository.(*jsonRepository)
		if !ok {
			return fmt.Errorf("session storage: turn rows require the JSON repository (got %T)", repository)
		}
		count, appendErr := appendTurnConversation(concrete.layout, Key{ProjectID: projectID, SessionID: turn.SessionID}, turn)
		written = count
		return appendErr
	})
	return written, err
}

// appendTurnConversation 落一轮的行：先看这一轮是否已经落过（幂等），再按发布点续号提交。
func appendTurnConversation(layout *storeEngine, key Key, turn storesession.TurnConversation) (int, error) {
	published, err := turnConversationPublished(layout, key, turn.TurnID)
	if err != nil {
		return 0, err
	}
	if published {
		return 0, nil
	}
	return appendUnsequencedCommit(layout, key, turn.CommitID(), turn.Rows())
}

// appendUnsequencedCommit 是"调用方只有正文、没有 seq"的提交入口：在 messageMu 内读
// 发布点、按发布点续号，再走与其它写者同一个提交实现。存储层照旧不现造 seq 的语义
// ——它只是**替不知道发布点的写者**念一次发布点。
func appendUnsequencedCommit(layout *storeEngine, key Key, commitID string, rows []Event) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	layout.mu(key, moduleMessage).Lock()
	defer layout.mu(key, moduleMessage).Unlock()
	head, err := layout.readMessageHeadLocked(key)
	if err != nil {
		return 0, err
	}
	base := head.LastSeq
	for index := range rows {
		rows[index].Seq = base + uint64(index) + 1
	}
	if _, err := layout.messageCommitLocked(key, commitID, rows); err != nil {
		return 0, err
	}
	return len(rows), nil
}

// turnConversationPublished 报告"这一轮的行是否已经落过"（只读尾部窗口，不解整段历史）。
//
// 判据取"尾部窗口里有没有 task_id == turnID 的行"——回合行的 task_id 就是 turn_id，
// 其它写者（应用层回合提交的行用 request_id）不会撞上。之所以不拿 head 上的提交凭据
// 判：那张凭据会被别的写者（标题 / 压缩 / 另一条回合提交）覆盖，只在紧邻重投时成立。
func turnConversationPublished(layout *storeEngine, key Key, turnID string) (bool, error) {
	turnID = strings.TrimSpace(turnID)
	if turnID == "" {
		return false, nil
	}
	head, err := layout.readMessageHead(key)
	if err != nil {
		return false, err
	}
	if head.LastSeq == 0 {
		return false, nil
	}
	from := uint64(1)
	if head.LastSeq > turnRowsProbeWindow {
		from = head.LastSeq - turnRowsProbeWindow + 1
	}
	rows, err := layout.readRows(key, from, head.LastSeq)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, row := range rows {
		if row.TaskID == turnID {
			return true, nil
		}
	}
	return false, nil
}
