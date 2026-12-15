package session

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// imageSuffix 把随行图片压成断言用的小尾巴（没有图 = 空串，行为不变）。
func imageSuffix(images []dto.ComposerImage) string {
	if len(images) == 0 {
		return ""
	}
	suffix := "+images"
	for _, image := range images {
		suffix += ":" + image.Ref
	}
	return suffix
}

// TestSubmitApplicationCarriesImagesToSubmitter 证明带图入口与纯文本入口走同一份
// 准入顺序，且图片原样交到提交口（图片属于这一条输入，不能在中途丢）。
func TestSubmitApplicationCarriesImagesToSubmitter(t *testing.T) {
	var got []dto.ComposerImage
	application := NewSubmit(SubmitDeps{
		Materialize: func(string, string) error { return nil },
		Loaded:      func(string) (bool, bool) { return true, false },
		Resume:      func(string) error { return nil },
		Submit: func(_ context.Context, _ string, _ string, images []dto.ComposerImage) error {
			got = images
			return nil
		},
	})
	images := []dto.ComposerImage{{Ref: "media:aaa", Name: "shot.png", MimeType: "image/png", Bytes: 12}}
	if err := application.SubmitToSessionWithImages(context.Background(), "s1", "看一看", images); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Ref != "media:aaa" {
		t.Fatalf("images = %+v", got)
	}
}

// documentSuffix 把随行文档压成断言用的小尾巴（没有文档 = 空串）。
func documentSuffix(documents []dto.ComposerDocument) string {
	if len(documents) == 0 {
		return ""
	}
	suffix := "+documents"
	for _, document := range documents {
		suffix += ":" + document.Ref
	}
	return suffix
}

// TestSubmitApplicationCarriesDocumentsToSubmitter 证明带附件入口与带图/纯文本
// 入口走同一份准入顺序，且图片与文档原样交到提交口（文档属于这一条输入，
// 不能在中途丢）。
func TestSubmitApplicationCarriesDocumentsToSubmitter(t *testing.T) {
	var gotImages []dto.ComposerImage
	var gotDocuments []dto.ComposerDocument
	var gotModelInput string
	application := NewSubmit(SubmitDeps{
		Materialize: func(string, string) error { return nil },
		Loaded:      func(string) (bool, bool) { return true, false },
		Resume:      func(string) error { return nil },
		DocumentModelInput: func(_ context.Context, _ string, documents []dto.ComposerDocument) (string, error) {
			if len(documents) != 1 || documents[0].Ref != "doc:aaa" {
				t.Fatalf("resolver documents = %+v", documents)
			}
			return "<attachment name=\"合同.docx\">nonce</attachment>", nil
		},
		SubmitWithAttachmentsReceipt: func(
			_ context.Context,
			_ string, _ string,
			images []dto.ComposerImage,
			documents []dto.ComposerDocument,
			modelInput, _ string,
		) (dto.ChatReceipt, error) {
			gotImages = images
			gotDocuments = documents
			gotModelInput = modelInput
			return dto.ChatReceipt{Accepted: true}, nil
		},
	})
	images := []dto.ComposerImage{{Ref: "media:aaa", Name: "shot.png", MimeType: "image/png", Bytes: 12}}
	documents := []dto.ComposerDocument{{Ref: "doc:aaa", Name: "合同.docx", Kind: "document"}}
	if _, err := application.SubmitToSessionWithAttachmentsReceipt(
		context.Background(), "s1", "看一看", images, documents, "client-1",
	); err != nil {
		t.Fatal(err)
	}
	if len(gotImages) != 1 || gotImages[0].Ref != "media:aaa" {
		t.Fatalf("images = %+v", gotImages)
	}
	if len(gotDocuments) != 1 || gotDocuments[0].Ref != "doc:aaa" {
		t.Fatalf("documents = %+v", gotDocuments)
	}
	if !strings.Contains(gotModelInput, "nonce") {
		t.Fatalf("模型输入没带文档内联内容/诊断: %q", gotModelInput)
	}
}

func TestSubmitApplicationRejectsDocumentModelInputFailureWhole(t *testing.T) {
	called := false
	application := NewSubmit(SubmitDeps{
		Materialize: func(string, string) error { return nil },
		Loaded:      func(string) (bool, bool) { return true, false },
		Resume:      func(string) error { return nil },
		DocumentModelInput: func(context.Context, string, []dto.ComposerDocument) (string, error) {
			return "", errors.New("读取文档失败")
		},
		SubmitWithAttachmentsReceipt: func(
			context.Context, string, string, []dto.ComposerImage, []dto.ComposerDocument, string, string,
		) (dto.ChatReceipt, error) {
			called = true
			return dto.ChatReceipt{Accepted: true}, nil
		},
	})
	_, err := application.SubmitToSessionWithAttachmentsReceipt(
		context.Background(), "s1", "读文档", nil,
		[]dto.ComposerDocument{{Ref: "doc:aaa", Name: "note.txt"}}, "client-1",
	)
	if err == nil || !strings.Contains(err.Error(), "读取文档失败") {
		t.Fatalf("文档读取失败必须整条拒绝，实际 %v", err)
	}
	if called {
		t.Fatal("文档读取失败仍调用了提交口")
	}
}

func TestSubmitApplicationRejectsDocumentsWithoutModelInputResolver(t *testing.T) {
	called := false
	application := NewSubmit(SubmitDeps{
		Materialize: func(string, string) error { return nil },
		Loaded:      func(string) (bool, bool) { return true, false },
		Resume:      func(string) error { return nil },
		SubmitWithAttachmentsReceipt: func(
			context.Context, string, string, []dto.ComposerImage, []dto.ComposerDocument, string, string,
		) (dto.ChatReceipt, error) {
			called = true
			return dto.ChatReceipt{Accepted: true}, nil
		},
	})
	_, err := application.SubmitToSessionWithAttachmentsReceipt(
		context.Background(), "s1", "读文档", nil,
		[]dto.ComposerDocument{{Ref: "doc:aaa", Name: "note.txt"}}, "",
	)
	if err == nil {
		t.Fatal("带文档却没有模型输入解析面时必须显式失败（不可静默丢文档内容）")
	}
	if called {
		t.Fatal("缺少模型输入解析面仍调用了提交口")
	}
}

// TestSubmitApplicationRejectsDocumentsWithoutAttachmentSubmitter 钉住"不静默丢
// 文档"：装配只给了旧提交口（不带文档）时，带文档的提交必须显式失败。
func TestSubmitApplicationRejectsDocumentsWithoutAttachmentSubmitter(t *testing.T) {
	called := false
	application := NewSubmit(SubmitDeps{
		Materialize: func(string, string) error { return nil },
		Loaded:      func(string) (bool, bool) { return true, false },
		Resume:      func(string) error { return nil },
		Submit: func(context.Context, string, string, []dto.ComposerImage) error {
			called = true
			return nil
		},
	})
	err := application.SubmitToSessionWithAttachments(
		context.Background(), "s1", "看文档", nil,
		[]dto.ComposerDocument{{Ref: "doc:aaa"}},
	)
	if err == nil {
		t.Fatal("没有文档提交口时必须失败")
	}
	if called {
		t.Fatal("失败时不该把输入交给旧提交口（那会丢掉文档）")
	}
}

func TestSubmitApplicationMaterializesAndRoutesExplicitSession(t *testing.T) {
	var calls []string
	loaded := false
	contentUnloaded := false
	application := NewSubmit(SubmitDeps{
		Materialize: func(sessionID, text string) error {
			calls = append(calls, "materialize:"+sessionID+":"+text)
			return nil
		},
		Loaded: func(sessionID string) (bool, bool) {
			calls = append(calls, "loaded:"+sessionID)
			return loaded, contentUnloaded
		},
		Resume: func(sessionID string) error {
			calls = append(calls, "resume:"+sessionID)
			return nil
		},
		Submit: func(_ context.Context, sessionID, text string, images []dto.ComposerImage) error {
			calls = append(calls, "submit:"+sessionID+":"+text+imageSuffix(images))
			return nil
		},
	})

	if err := application.SubmitToSession(context.Background(), " s1 ", " hello "); err != nil {
		t.Fatal(err)
	}
	want := []string{"materialize:s1: hello ", "loaded:s1", "resume:s1", "submit:s1: hello "}
	if len(calls) != len(want) {
		t.Fatalf("calls = %v", calls)
	}
	for index := range want {
		if calls[index] != want[index] {
			t.Fatalf("calls = %v, want %v", calls, want)
		}
	}

	calls = nil
	loaded, contentUnloaded = true, false
	if err := application.SubmitToSession(context.Background(), "s1", "next"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 3 || calls[1] != "loaded:s1" || calls[2] != "submit:s1:next" {
		t.Fatalf("loaded calls = %v", calls)
	}
}

func TestSubmitApplicationStopsOnMaterializeFailure(t *testing.T) {
	materializeErr := errors.New("materialize failed")
	application := NewSubmit(SubmitDeps{
		Materialize: func(string, string) error { return materializeErr },
	})
	if err := application.SubmitToSession(context.Background(), "s1", "text"); !errors.Is(err, materializeErr) {
		t.Fatalf("err = %v", err)
	}
	if err := application.SubmitToSession(context.Background(), " ", "text"); err == nil {
		t.Fatal("empty session ID must fail")
	}
}

func TestSubmitApplicationDoesNotResumeFreshlyMaterializedDraft(t *testing.T) {
	var calls []string
	application := NewSubmit(SubmitDeps{
		IsDraftTarget: func(sessionID string) bool { return sessionID == "draft-1" },
		Materialize: func(sessionID, text string) error {
			calls = append(calls, "materialize:"+sessionID)
			return nil
		},
		Loaded: func(sessionID string) (bool, bool) {
			calls = append(calls, "loaded:"+sessionID)
			return false, true
		},
		Resume: func(sessionID string) error {
			calls = append(calls, "resume:"+sessionID)
			return errors.New("record missing")
		},
		Submit: func(_ context.Context, sessionID, text string, _ []dto.ComposerImage) error {
			calls = append(calls, "submit:"+sessionID)
			return nil
		},
	})
	if err := application.SubmitToSession(context.Background(), "draft-1", "第一问"); err != nil {
		t.Fatal(err)
	}
	want := []string{"materialize:draft-1", "loaded:draft-1", "submit:draft-1"}
	if len(calls) != len(want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
	for index := range want {
		if calls[index] != want[index] {
			t.Fatalf("calls = %v, want %v", calls, want)
		}
	}
}

func TestSubmitApplicationRoutesSigilsWithoutChatFallback(t *testing.T) {
	var routed string
	application := NewSubmit(SubmitDeps{
		Materialize: func(string, string) error { return nil },
		Loaded:      func(string) (bool, bool) { return true, false },
		Resume:      func(string) error { return nil },
		RouteSigil: func(_ context.Context, sessionID, text string) error {
			routed = sessionID + ":" + text
			return nil
		},
		Submit: func(context.Context, string, string, []dto.ComposerImage) error {
			t.Fatal("sigil input must not degrade to conversation submit")
			return nil
		},
	})
	if err := application.SubmitToSession(context.Background(), "s1", "$review"); err != nil {
		t.Fatal(err)
	}
	if routed != "s1:$review" {
		t.Fatalf("routed sigil = %q", routed)
	}
}
