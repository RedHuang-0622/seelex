package sessionstate

// Domain 的 actor 化实现（无锁化：注册表 + 视图指针 V 由单一 goroutine
// 显式持有，channel 命令；取代原 sync.RWMutex）。
//
// 共享面 G=(V, registry, …)：V 与会话注册表是唯一跨会话共享状态，收进
// actor 后不再有任何共享 mutex。每会话数据（View/Chat/Queue）仍在单元
// 内部串行（下一阶段 per-session actor）。

import (
	"context"
	"sync"
)

var domainReplyPool = sync.Pool{
	New: func() any {
		return make(chan domainReply, 1)
	},
}

type domainCmdKind int

const (
	domainCmdRegister domainCmdKind = iota
	domainCmdRemove
	domainCmdUnit
	domainCmdUnitAndActive
	domainCmdUnitIDs
	domainCmdLive
	domainCmdSetActive
	domainCmdActiveID
	// 进程内 role/teammate 回合的活登记表（见 role_turn_cancel.go）。它不是
	// SessionUnit：role 回合是派生执行面，登记成单元会让 UnitIDs/Live 与
	// "任意会话在跑"的判据把空闲角色误读成在跑聊天回合。
	domainCmdRegisterRoleTurn
	domainCmdReleaseRoleTurn
	domainCmdTakeRoleTurn
	domainCmdRoleTurnIDs
	// domainCmdClose 请求 actor 停止：由唯一所有者关闭 stopCh，Close 因此
	// 天然幂等，且不需要在 Domain 上挂额外共享状态（见共享面约束）。
	domainCmdClose
)

type domainReply struct {
	unit   *SessionUnit
	ids    []string
	live   int
	active string
	// token 是 roleTurn 登记的世代号（release 只清自己那一项）。
	token uint64
	// roleTurnCancel 是 takeRoleTurn 交回的取消函数（无登记 = nil）。
	roleTurnCancel context.CancelFunc
}

type domainCmd struct {
	kind  domainCmdKind
	unit  *SessionUnit
	sid   string
	reply chan domainReply
	// roleTurn 命令的三个载荷：归属主会话（枚举用）、取消函数、世代号（释放用）。
	mainSID string
	cancel  context.CancelFunc
	token   uint64
}

// Domain 是会话域：actor 持有 units 注册表与 activeID（V 指针）。
// 方法经 channel 命令与单 goroutine 交互，无互斥锁。
type Domain struct {
	cmds   chan domainCmd
	stopCh chan struct{}
	done   chan struct{}
}

// NewDomain 启动会话域 actor（单 goroutine 持有注册表与 V）。
func NewDomain() *Domain {
	domain := &Domain{
		cmds:   make(chan domainCmd, 64),
		stopCh: make(chan struct{}),
		done:   make(chan struct{}),
	}
	go domain.loop()
	return domain
}

// loop 是注册表与 V 的唯一所有者。
func (domain *Domain) loop() {
	defer close(domain.done)
	units := make(map[string]*SessionUnit)
	// roleTurns 是进程内 role/teammate 回合的活登记表（键 = 角色会话 ID）；
	// 与 units 分开持有，不参与 Live()/UnitIDs()（它们问的是"聊天会话"）。
	roleTurns := make(map[string]roleTurnRegistration)
	var roleTurnSeq uint64
	activeID := ""
	for {
		select {
		case cmd := <-domain.cmds:
			switch cmd.kind {
			case domainCmdRegister:
				if cmd.unit != nil {
					units[cmd.unit.ID] = cmd.unit
				}
				domain.reply(cmd, domainReply{})
			case domainCmdRemove:
				delete(units, cmd.sid)
				domain.reply(cmd, domainReply{})
			case domainCmdUnit:
				domain.reply(cmd, domainReply{unit: units[cmd.sid]})
			case domainCmdUnitAndActive:
				domain.reply(cmd, domainReply{unit: units[cmd.sid], active: activeID})
			case domainCmdUnitIDs:
				ids := make([]string, 0, len(units))
				for sid := range units {
					ids = append(ids, sid)
				}
				domain.reply(cmd, domainReply{ids: ids})
			case domainCmdLive:
				domain.reply(cmd, domainReply{live: len(units)})
			case domainCmdSetActive:
				activeID = cmd.sid
				domain.reply(cmd, domainReply{})
			case domainCmdActiveID:
				domain.reply(cmd, domainReply{active: activeID})
			case domainCmdRegisterRoleTurn:
				roleTurnSeq++
				roleTurns[cmd.sid] = roleTurnRegistration{
					mainSessionID: cmd.mainSID,
					cancel:        cmd.cancel,
					token:         roleTurnSeq,
				}
				domain.reply(cmd, domainReply{token: roleTurnSeq})
			case domainCmdReleaseRoleTurn:
				// 只清自己那一项：旧回合的 release 不得抹掉后来那一轮的新登记。
				if entry, ok := roleTurns[cmd.sid]; ok && entry.token == cmd.token {
					delete(roleTurns, cmd.sid)
				}
				domain.reply(cmd, domainReply{})
			case domainCmdTakeRoleTurn:
				entry, ok := roleTurns[cmd.sid]
				if ok {
					delete(roleTurns, cmd.sid)
				}
				domain.reply(cmd, domainReply{roleTurnCancel: entry.cancel})
			case domainCmdRoleTurnIDs:
				ids := make([]string, 0, len(roleTurns))
				for sid, entry := range roleTurns {
					if entry.mainSessionID == cmd.mainSID {
						ids = append(ids, sid)
					}
				}
				domain.reply(cmd, domainReply{ids: ids})
			case domainCmdClose:
				close(domain.stopCh)
				return
			}
		case <-domain.stopCh:
			return
		}
	}
}

func (domain *Domain) reply(cmd domainCmd, reply domainReply) {
	if cmd.reply != nil {
		cmd.reply <- reply
	}
}

func (domain *Domain) send(cmd domainCmd) {
	if domain == nil {
		return
	}
	select {
	case domain.cmds <- cmd:
	case <-domain.stopCh:
	}
}

func (domain *Domain) call(cmd domainCmd) domainReply {
	if domain == nil {
		return domainReply{}
	}
	reply := domainReplyPool.Get().(chan domainReply)
	cmd.reply = reply
	domain.send(cmd)
	select {
	case result := <-reply:
		domainReplyPool.Put(reply)
		return result
	case <-domain.stopCh:
		return domainReply{}
	}
}

// Register 注册一个会话单元。等 actor 回包：注册返回后即对所有 goroutine
// 可见，不存在"刚注册尚不可命中"的窗口。
func (domain *Domain) Register(unit *SessionUnit) {
	if domain == nil {
		return
	}
	domain.call(domainCmd{kind: domainCmdRegister, unit: unit})
}

// Remove 注销会话单元（unload 后调用）。等回包，理由同 Register。
func (domain *Domain) Remove(sid string) {
	if domain == nil {
		return
	}
	domain.call(domainCmd{kind: domainCmdRemove, sid: sid})
}

// Unit 返回指定会话单元；不存在时返回 nil。
func (domain *Domain) Unit(sid string) *SessionUnit {
	return domain.call(domainCmd{kind: domainCmdUnit, sid: sid}).unit
}

// UnitAndActive 在单次 actor 往返中同时返回指定会话单元与当前活跃会话 ID。
func (domain *Domain) UnitAndActive(sid string) (*SessionUnit, string) {
	reply := domain.call(domainCmd{kind: domainCmdUnitAndActive, sid: sid})
	return reply.unit, reply.active
}

// UnitIDs 返回全部驻留会话 ID（排序由调用方负责）。
func (domain *Domain) UnitIDs() []string {
	return domain.call(domainCmd{kind: domainCmdUnitIDs}).ids
}

// Live 返回当前驻留会话数（测试与监控用）。
func (domain *Domain) Live() int {
	return domain.call(domainCmd{kind: domainCmdLive}).live
}

// SetActive 移动当前视图指针 V（hot_attach / cold_load 发布后调用）。
// 必须等 actor 回包：视图指针是事件投递端判定会话归属的依据，fire-and-forget
// 会让紧随其后读取 ActiveID 的路径（发布、流式增量）看到旧指针。
func (domain *Domain) SetActive(sid string) {
	if domain == nil {
		return
	}
	domain.call(domainCmd{kind: domainCmdSetActive, sid: sid})
}

// ActiveID 返回当前视图指针指向的会话 ID。
func (domain *Domain) ActiveID() string {
	return domain.call(domainCmd{kind: domainCmdActiveID}).active
}

// Close 停止会话域 actor（幂等；Shutdown/测试 teardown 使用）。关闭是 actor
// 自己的一条命令：stopCh 只由唯一所有者关闭，所以重复与并发 Close 都不会
// panic（原 select+close 组合可让两个 goroutine 同时通过检查），且调用方
// 返回后确信不再有命令被消费。
func (domain *Domain) Close() {
	if domain == nil {
		return
	}
	domain.send(domainCmd{kind: domainCmdClose})
	<-domain.done
}
