package conversation

import (
	"context"
	"strings"

	"github.com/RedHuang-0622/seelex/application/prompt"
	sessioncase "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// Request is the immutable accepted-turn payload.
type Request struct {
	DisplayInput string
	ModelInput   string
	Skills       []prompt.PromptLayer
	Budget       prompt.ReActBudget
	// ClientMsgIDs are the stable frontend submission identities for this
	// input. Queued batches union them so one promoted user row can retire all
	// optimistic rows it replaced.
	ClientMsgIDs []string
	// Images 是这次输入随行附上的图片（输入框拖拽 / 粘贴）。它跟着 Request
	// 一起走完整条队列：入队时随 Payload 存下，晋升时按批次合并，起始时写进
	// 这条 user 事件行——图片因此永远属于"用户发的那一句话"，而不是"当时
	// 队列里恰好有谁"。
	Images []dto.ComposerImage
	// Documents 是这次输入随行附上的文档（输入框文件选择器）。与 Images 同一条
	// 纪律：随 Request 走完整条队列，晋升时按批次合并，起始时写进这条 user 事件
	// 行。只带 ref + 展示元数据，字节留在会话媒体分区，不作为 provider 请求载荷。
	Documents []dto.ComposerDocument
	// SpeakerRoleName 是本回合**人设主体**（v30 M2 尾巴，同室多 Dot 人设切换）：
	// 宿主 persona 层按棒切换时（contract/hub.TurnSpeakerFromContext）写入；
	// 本回合追加的 assistant/tool 行的发言者归属（RoleName）随它落盘——共享
	// 会话的视角投影据此判定"谁说的"（S02）。空 = 固定人设回合（旧语义）。
	SpeakerRoleName string
}

// RequestDeps supplies model-envelope parsing and wrapping rules owned by the
// existing Skill context path.
type RequestDeps struct {
	ParseModelEnvelope func(input string) (display string, bodyOffset int, ok bool)
	WrapModelInput     func(display, body string) string
}

// RequestApplication owns request construction and queue-batch merging.
type RequestApplication struct {
	deps RequestDeps
}

// NewRequestApplication constructs the request factory.
func NewRequestApplication(deps RequestDeps) *RequestApplication {
	return &RequestApplication{deps: deps}
}

// NewRequest freezes one accepted input and its Skill layers (no images).
//
// 从耐久队列恢复的输入只带正文（落盘的队列行不带图片），恢复路径因此不补图：
// 宁可"重启后这条排队消息没有缩略图"，也不给一条旧消息挂上不属于它的图。
func (application *RequestApplication) NewRequest(input string, layers []prompt.PromptLayer) Request {
	return application.NewRequestWithImages(input, layers, nil)
}

// NewRequestWithImages 冻结一条**带图**输入：图片随这条请求一起走完整条队列。
//
// 用两个入口而不是把 images 塞进所有调用方：纯文本调用方（耐久队列恢复、命令路由）
// 只关心正文，它们不该为"多一个 nil"改签名；带图的入口只有提交那一条路。
func (application *RequestApplication) NewRequestWithImages(
	input string,
	layers []prompt.PromptLayer,
	images []dto.ComposerImage,
) Request {
	return application.NewRequestWithAttachments(input, layers, images, nil)
}

// NewRequestWithAttachments 冻结一条**带附件**输入：图片与文档随这条请求一起走
// 完整条队列。NewRequestWithImages 委托到这里，附件归一（去空 ref、按 ref 去重保序）
// 只有一份实现。
func (application *RequestApplication) NewRequestWithAttachments(
	input string,
	layers []prompt.PromptLayer,
	images []dto.ComposerImage,
	documents []dto.ComposerDocument,
) Request {
	display := strings.TrimSpace(input)
	return Request{
		DisplayInput: display,
		ModelInput:   display,
		Skills:       SelectedSkillLayers(layers),
		Images:       normalizeRequestAttachments(images, func(image *dto.ComposerImage) *string { return &image.Ref }),
		Documents:    normalizeRequestAttachments(documents, func(document *dto.ComposerDocument) *string { return &document.Ref }),
	}
}

// SubmitForWithAttachmentsModelReceipt 是带附件提交的模型输入扩展：modelInput 只拼进
// Request.ModelInput，不进 DisplayInput。它也是带附件提交的**唯一**准入实现；
// SubmitForWithAttachmentsReceipt 以空 modelInput 委托到这里。
func (application *SubmissionApplication) SubmitForWithAttachmentsModelReceipt(
	ctx context.Context,
	sessionID, input string,
	images []dto.ComposerImage,
	documents []dto.ComposerDocument,
	modelInput, clientMsgID string,
) (dto.ChatReceipt, error) {
	request := application.requestFor(sessionID, input, images, documents).
		WithModelInputSuffix(modelInput).
		WithClientMsgIDs(clientMsgID)
	if starter, ok := application.deps.Start.(TurnAdmissionStarter); ok {
		return starter.StartForAdmission(ctx, sessionID, request)
	}
	if err := application.deps.Start.StartFor(ctx, sessionID, request); err != nil {
		return dto.ChatReceipt{}, err
	}
	return dto.ChatReceipt{
		Accepted: true, SessionID: sessionID, ClientMsgID: requestClientMsgID(request),
		State: dto.RecoveryLive,
	}, nil
}

// WithModelInputSuffix appends model-only context (for example inlined document
// attachment text or actionable diagnostics) to ModelInput. DisplayInput stays
// untouched so the user message bubble and transcript row keep the original text.
func (request Request) WithModelInputSuffix(suffix string) Request {
	suffix = strings.TrimSpace(suffix)
	if suffix == "" {
		return request
	}
	if request.ModelInput == "" {
		request.ModelInput = suffix
	} else {
		request.ModelInput = request.ModelInput + "\n\n" + suffix
	}
	return request
}

// WithClientMsgIDs attaches stable submission identities to one accepted
// request. Empty/duplicate IDs are ignored.
func (request Request) WithClientMsgIDs(ids ...string) Request {
	request.ClientMsgIDs = normalizeClientMsgIDs(append(request.ClientMsgIDs, ids...))
	return request
}

func normalizeClientMsgIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// normalizeRequestAttachments 收下一条输入随行的附件：去空 ref、按 ref 去重并
// 保序。图片与文档共用这一份判据（都是内容寻址的 ref），只在取/写 ref 字段时
// 由调用方给出投影，不各写一份去重循环。
//
// 为什么去重放在这里：同一次提交里不该出现两条同 ref（内容寻址下就是同一个附件），
// 前端已经去过一次，但请求是跨层载荷——到了这一层仍然只按**唯一判据**（ref）判，
// 免得未来第二个调用方送进重复条目。
func normalizeRequestAttachments[T any](items []T, refField func(*T) *string) []T {
	if len(items) == 0 {
		return nil
	}
	out := make([]T, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for index := range items {
		ref := refField(&items[index])
		value := strings.TrimSpace(*ref)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		*ref = value
		out = append(out, items[index])
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// QueuedRequests restores valid request payloads from opaque queue rows.
func (*RequestApplication) QueuedRequests(requests []sessioncase.QueuedRequest) []Request {
	out := make([]Request, 0, len(requests))
	for _, request := range requests {
		if payload, ok := request.Payload.(Request); ok {
			out = append(out, payload)
		}
	}
	return out
}

// Combine merges a promoted queue batch with the existing separator and Skill
// merge semantics.
func (application *RequestApplication) Combine(requests []Request) Request {
	displays := make([]string, 0, len(requests))
	models := make([]string, 0, len(requests))
	decorated := false
	combined := Request{}
	for _, request := range requests {
		displays = append(displays, request.DisplayInput)
		_, bodyOffset, ok := application.deps.ParseModelEnvelope(request.ModelInput)
		if ok {
			decorated = true
			models = append(models, request.ModelInput[bodyOffset:])
		} else {
			models = append(models, request.ModelInput)
		}
	}
	display := strings.Join(displays, "\n---\n")
	model := strings.Join(models, "\n---\n")
	if decorated {
		model = application.deps.WrapModelInput(display, model)
	}
	combined.DisplayInput = display
	combined.ModelInput = model
	for _, request := range requests {
		combined.Skills = mergeSkillLayers(combined.Skills, request.Skills)
	}
	// 图片/文档跟正文同批次合并：排队期间用户可能先后附过图或文档，晋升成一条
	// 消息时它们全属于这一句（正文也是这么拼起来的），因此按送入顺序铺开、按 ref
	// 去重。两类附件共用同一份归一实现（normalizeRequestAttachments）。
	for _, request := range requests {
		combined.Images = append(combined.Images, request.Images...)
		combined.Documents = append(combined.Documents, request.Documents...)
		combined.ClientMsgIDs = append(combined.ClientMsgIDs, request.ClientMsgIDs...)
	}
	combined.Images = normalizeRequestAttachments(combined.Images, func(image *dto.ComposerImage) *string { return &image.Ref })
	combined.Documents = normalizeRequestAttachments(combined.Documents, func(document *dto.ComposerDocument) *string { return &document.Ref })
	combined.ClientMsgIDs = normalizeClientMsgIDs(combined.ClientMsgIDs)
	return combined
}

// ChatRequestDisplays extracts display inputs.
func ChatRequestDisplays(requests []Request) []string {
	displays := make([]string, len(requests))
	for index, request := range requests {
		displays[index] = request.DisplayInput
	}
	return displays
}

// QueuedInputRefs extracts non-empty display inputs.
func QueuedInputRefs(queue []Request) []string {
	refs := make([]string, 0, len(queue))
	for _, request := range queue {
		if input := strings.TrimSpace(request.DisplayInput); input != "" {
			refs = append(refs, input)
		}
	}
	return refs
}

// SelectedSkillLayers filters frozen Skill layers.
func SelectedSkillLayers(layers []prompt.PromptLayer) []prompt.PromptLayer {
	skilled := make([]prompt.PromptLayer, 0, len(layers))
	for _, layer := range layers {
		if layer.Kind == "skill" {
			skilled = append(skilled, layer)
		}
	}
	return skilled
}

func mergeSkillLayers(current, incoming []prompt.PromptLayer) []prompt.PromptLayer {
	for _, layer := range incoming {
		found := false
		for index := range current {
			if current[index].Name == layer.Name {
				current[index] = layer
				found = true
				break
			}
		}
		if !found {
			current = append(current, layer)
		}
	}
	return current
}
