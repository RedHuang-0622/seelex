package sessiondapp

// sessiond_chat_attachments_test.go —— conversation.chat 的**带文档**分支判据。
//
// 现场是两格假端口：媒体解析面（documentRefResolver）与附件提交面
// （attachmentChatSubmitter）。判据要证明：
//
//  1. document_refs 在本会话媒体分区解析成 []dto.ComposerDocument 后，交给附件感知
//     提交面的**同一条**提交（ref 不丢、顺序不变、text / client_msg_id 透传）；
//  2. 回执原样回到宿主（queued / job_handle / turn_id / client_msg_id 不丢）；
//  3. 解析失败 / 解析面缺席 / ref 全空 都整条显式拒绝，且提交面一次都不被调用
//     （不写一条指着打不开的文档的消息）；
//  4. 文档只走主会话（子代理窗口显式拒绝）。
//
// hub 侧只做 JSON 透传：`ConversationChatParams` 解出 document_refs 是这里"handler
// 收到 refs"的同一份形状，最后一个用例钉住这个往返。

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

type fakeDocumentResolver struct {
	calls          int
	sessionID      string
	refs           []string
	documents      []dto.ComposerDocument
	err            error
	imageCalls     int
	imageSessionID string
	imageRefs      []string
	images         []dto.ComposerImage
	imageErr       error
}

func (resolver *fakeDocumentResolver) ResolveUserDocuments(
	_ context.Context,
	sessionID string,
	refs []string,
) ([]dto.ComposerDocument, error) {
	resolver.calls++
	resolver.sessionID = sessionID
	resolver.refs = append([]string(nil), refs...)
	return resolver.documents, resolver.err
}

func (resolver *fakeDocumentResolver) ResolveUserImages(
	_ context.Context,
	sessionID string,
	refs []string,
) ([]dto.ComposerImage, error) {
	resolver.imageCalls++
	resolver.imageSessionID = sessionID
	resolver.imageRefs = append([]string(nil), refs...)
	return resolver.images, resolver.imageErr
}

type fakeAttachmentChatSubmitter struct {
	calls                        int
	sessionID, text, clientMsgID string
	images                       []dto.ComposerImage
	documents                    []dto.ComposerDocument
	receipt                      dto.ChatReceipt
	err                          error
}

func (submitter *fakeAttachmentChatSubmitter) SubmitToSessionWithAttachmentsReceipt(
	_ context.Context,
	sessionID, text string,
	images []dto.ComposerImage,
	documents []dto.ComposerDocument,
	clientMsgID string,
) (dto.ChatReceipt, error) {
	submitter.calls++
	submitter.sessionID = sessionID
	submitter.text = text
	submitter.clientMsgID = clientMsgID
	submitter.images = append([]dto.ComposerImage(nil), images...)
	submitter.documents = append([]dto.ComposerDocument(nil), documents...)
	if submitter.err != nil {
		return dto.ChatReceipt{}, submitter.err
	}
	receipt := submitter.receipt
	return receipt, nil
}

func documentChatRequest(refs ...string) dto.ConversationChatRequest {
	return dto.ConversationChatRequest{
		Message: "读这两份", ClientMsgID: "submit-doc-1", DocumentRefs: refs,
	}
}

func mainSessionRef(sessionID string) dto.ConversationSessionRef {
	return dto.ConversationSessionRef{Kind: dto.ConversationMain, SessionID: sessionID}
}

func TestChatDocumentRefsSubmitThroughAttachmentOwner(t *testing.T) {
	resolved := []dto.ComposerDocument{
		{Ref: "doc:quarterly-1", Name: "季度报告.docx", Kind: dto.ComposerDocumentKind},
		{Ref: "doc:budget-2", Name: "预算.xlsx", Kind: dto.ComposerDocumentKind},
	}
	resolver := &fakeDocumentResolver{documents: resolved}
	submitter := &fakeAttachmentChatSubmitter{receipt: dto.ChatReceipt{
		Accepted: true, Queued: true, QueueIndex: 1, JobHandle: "job-7", TurnID: "turn-7",
	}}

	receipt, err := submitChatWithDocumentRefs(
		context.Background(),
		mainSessionRef("sess-doc"),
		documentChatRequest("doc:quarterly-1", "doc:budget-2"),
		submitter, resolver,
	)
	if err != nil {
		t.Fatalf("带文档提交: %v", err)
	}
	if resolver.calls != 1 || resolver.sessionID != "sess-doc" {
		t.Fatalf("文档 ref 没有按本会话解析：calls=%d session=%q", resolver.calls, resolver.sessionID)
	}
	if len(resolver.refs) != 2 || resolver.refs[0] != "doc:quarterly-1" || resolver.refs[1] != "doc:budget-2" {
		t.Fatalf("解析请求的 refs = %v", resolver.refs)
	}
	if submitter.calls != 1 {
		t.Fatalf("附件提交面调用 %d 次，期望 1 次", submitter.calls)
	}
	if submitter.sessionID != "sess-doc" || submitter.text != "读这两份" || submitter.clientMsgID != "submit-doc-1" {
		t.Fatalf("提交入参 = session:%q text:%q clientMsgID:%q",
			submitter.sessionID, submitter.text, submitter.clientMsgID)
	}
	if len(submitter.images) != 0 {
		t.Fatalf("文档提交不该造出图片附件: %+v", submitter.images)
	}
	if len(submitter.documents) != 2 ||
		submitter.documents[0].Ref != "doc:quarterly-1" ||
		submitter.documents[1].Ref != "doc:budget-2" {
		t.Fatalf("提交面收到的文档 = %+v", submitter.documents)
	}
	if !receipt.Accepted || !receipt.Queued || receipt.JobHandle != "job-7" ||
		receipt.TurnID != "turn-7" || receipt.ClientMsgID != "submit-doc-1" {
		t.Fatalf("回执被中间层改写/丢失: %+v", receipt)
	}
}

// TestChatDocumentRefsAlsoPreserveImageRefs 钉住 split 表单条同时带图片与文档时，
// 图片 ref 必须一起在本会话媒体分区解析并交给同一个提交口——否则模型仍能从随图
// 通道看到图片，但用户消息行与 JSONL 的 images 会是空的。
func TestChatDocumentRefsAlsoPreserveImageRefs(t *testing.T) {
	images := []dto.ComposerImage{{Ref: "media:shot-1", Name: "pixel.png", MimeType: "image/png", Bytes: 42}}
	documents := []dto.ComposerDocument{{Ref: "doc:note-1", Name: "note.txt", Kind: dto.ComposerDocumentKind}}
	resolver := &fakeDocumentResolver{images: images, documents: documents}
	submitter := &fakeAttachmentChatSubmitter{receipt: dto.ChatReceipt{Accepted: true}}

	request := documentChatRequest("doc:note-1")
	request.ImageRefs = []string{"media:shot-1"}
	if _, err := submitChatWithDocumentRefs(
		context.Background(), mainSessionRef("sess-mixed"), request, submitter, resolver,
	); err != nil {
		t.Fatalf("带图+文档提交: %v", err)
	}
	if resolver.imageCalls != 1 || resolver.imageSessionID != "sess-mixed" {
		t.Fatalf("图片 ref 没有按本会话解析：calls=%d session=%q", resolver.imageCalls, resolver.imageSessionID)
	}
	if len(resolver.imageRefs) != 1 || resolver.imageRefs[0] != "media:shot-1" {
		t.Fatalf("图片解析 refs = %v", resolver.imageRefs)
	}
	if submitter.calls != 1 {
		t.Fatalf("附件提交面调用 %d 次，期望 1 次", submitter.calls)
	}
	if len(submitter.images) != 1 || submitter.images[0].Ref != "media:shot-1" {
		t.Fatalf("提交面收到的图片 = %+v", submitter.images)
	}
	if len(submitter.documents) != 1 || submitter.documents[0].Ref != "doc:note-1" {
		t.Fatalf("提交面收到的文档 = %+v", submitter.documents)
	}
}

func TestChatDocumentRefsRejectUnresolvableImageRefWhole(t *testing.T) {
	resolver := &fakeDocumentResolver{
		documents: []dto.ComposerDocument{{Ref: "doc:note-1"}},
		imageErr:  errors.New("composer: 图片 \"media:gone\" 不在本会话媒体分区里"),
	}
	submitter := &fakeAttachmentChatSubmitter{}
	request := documentChatRequest("doc:note-1")
	request.ImageRefs = []string{"media:gone"}
	_, err := submitChatWithDocumentRefs(
		context.Background(), mainSessionRef("sess-mixed"), request, submitter, resolver,
	)
	if err == nil || !strings.Contains(err.Error(), "图片附件解析失败") {
		t.Fatalf("图片解析失败必须整条拒绝，实际 %v", err)
	}
	if submitter.calls != 0 {
		t.Fatalf("图片解析失败仍调用了提交面 %d 次", submitter.calls)
	}
}

func TestChatDocumentRefsRejectUnresolvableRefWhole(t *testing.T) {
	resolver := &fakeDocumentResolver{err: errors.New("composer: 文档 \"doc:gone\" 不在本会话媒体分区里")}
	submitter := &fakeAttachmentChatSubmitter{}

	_, err := submitChatWithDocumentRefs(
		context.Background(), mainSessionRef("sess-doc"),
		documentChatRequest("doc:gone"), submitter, resolver,
	)
	if err == nil {
		t.Fatal("解析失败必须整条拒绝")
	}
	if !strings.Contains(err.Error(), "文档附件解析失败") {
		t.Fatalf("错误文案要说明解析失败，实际 %q", err)
	}
	if submitter.calls != 0 {
		t.Fatalf("解析失败仍调用了提交面 %d 次：会写一条指着打不开的文档的消息", submitter.calls)
	}
}

func TestChatDocumentRefsRejectWhenResolverOrSubmitterMissing(t *testing.T) {
	submitter := &fakeAttachmentChatSubmitter{}
	if _, err := submitChatWithDocumentRefs(
		context.Background(), mainSessionRef("sess-doc"),
		documentChatRequest("doc:quarterly-1"), submitter, nil,
	); err == nil || !strings.Contains(err.Error(), "媒体解析面") {
		t.Fatalf("没有媒体解析面时必须显式失败，实际 %v", err)
	}
	if submitter.calls != 0 {
		t.Fatalf("没有解析面仍提交了 %d 次", submitter.calls)
	}

	resolver := &fakeDocumentResolver{documents: []dto.ComposerDocument{{Ref: "doc:quarterly-1"}}}
	if _, err := submitChatWithDocumentRefs(
		context.Background(), mainSessionRef("sess-doc"),
		documentChatRequest("doc:quarterly-1"), nil, resolver,
	); err == nil || !strings.Contains(err.Error(), "提交面未装配") {
		t.Fatalf("没有提交面时必须显式失败，实际 %v", err)
	}
}

func TestChatDocumentRefsRejectWhenNothingResolved(t *testing.T) {
	resolver := &fakeDocumentResolver{} // refs 全空时 media 侧回 (nil, nil)
	submitter := &fakeAttachmentChatSubmitter{}

	_, err := submitChatWithDocumentRefs(
		context.Background(), mainSessionRef("sess-doc"),
		documentChatRequest("   "), submitter, resolver,
	)
	if err == nil || !strings.Contains(err.Error(), "解析结果为空") {
		t.Fatalf("解析结果为空必须显式拒绝，实际 %v", err)
	}
	if submitter.calls != 0 {
		t.Fatalf("解析结果为空仍提交了 %d 次", submitter.calls)
	}
}

func TestChatDocumentRefsRejectSubagentWindow(t *testing.T) {
	resolver := &fakeDocumentResolver{documents: []dto.ComposerDocument{{Ref: "doc:quarterly-1"}}}
	submitter := &fakeAttachmentChatSubmitter{}

	_, err := submitChatWithDocumentRefs(
		context.Background(),
		dto.ConversationSessionRef{Kind: dto.ConversationSubagent, SessionID: "sub-1", MainSessionID: "sess-doc"},
		documentChatRequest("doc:quarterly-1"), submitter, resolver,
	)
	if err == nil || !strings.Contains(err.Error(), "只支持主会话") {
		t.Fatalf("子代理窗口带文档必须显式拒绝，实际 %v", err)
	}
	if resolver.calls != 0 || submitter.calls != 0 {
		t.Fatalf("子代理窗口不该解析/提交文档: resolve=%d submit=%d", resolver.calls, submitter.calls)
	}
}

// TestConversationChatParamsCarryDocumentRefsToHandler 钉住 hub → sessiond 这一跳的
// 唯一形状：hub 解出 params 再原样 encode 成 host.invoke.params，handler 再 decode 回
// 同一个类型——document_refs 必须活过两次 JSON 编解码；旧的纯文本 params 不许多出
// 这个键。
func TestConversationChatParamsCarryDocumentRefsToHandler(t *testing.T) {
	forwarded, err := json.Marshal(contracthub.ConversationChatParams{
		Ref:     mainSessionRef("sess-doc"),
		Request: documentChatRequest("doc:quarterly-1", "doc:budget-2"),
	})
	if err != nil {
		t.Fatal(err)
	}
	var handlerParams contracthub.ConversationChatParams
	if err := json.Unmarshal(forwarded, &handlerParams); err != nil {
		t.Fatalf("handler 解码 hub 转发的 params: %v", err)
	}
	if err := handlerParams.Validate(); err != nil {
		t.Fatalf("带 document_refs 的 params 被拒: %v", err)
	}
	refs := handlerParams.Request.DocumentRefs
	if len(refs) != 2 || refs[0] != "doc:quarterly-1" || refs[1] != "doc:budget-2" {
		t.Fatalf("handler 收到的 document_refs = %v", refs)
	}

	plain, err := json.Marshal(contracthub.ConversationChatParams{
		Ref:     mainSessionRef("sess-doc"),
		Request: dto.ConversationChatRequest{Message: "hello"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var plainWire map[string]any
	if err := json.Unmarshal(plain, &plainWire); err != nil {
		t.Fatal(err)
	}
	requestWire, _ := plainWire["request"].(map[string]any)
	if _, ok := requestWire["document_refs"]; ok {
		t.Fatalf("纯文本 params 带出了 document_refs（旧 wire 形状被改变）: %s", plain)
	}
}
