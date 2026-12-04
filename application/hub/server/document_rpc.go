package server

// document_rpc.go —— 板上文档三格（v31，形状见 contract/hub/document.go）。
//
// 与 workspace_rpc.go 的图片三方法同一形状：解码 → Validate → host.invoke → 解码回执。
// 板不解释文档业务（格式判据在 dto.DocumentFormatOf、落盘在会话媒体分区），
// 所以这里没有"预处理"也没有"兜底猜测"——参数不合法就在板上显式拒绝，
// 非法帧不许落到宿主再让宿主去猜。

import (
	"context"
	"encoding/json"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func handleMediaAttachDocument(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.MediaAttachDocumentParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "media.attach_document 参数无法解析: "+err.Error(),
			"检查 name/mime_type/kind/data")
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "media.attach_document 参数非法: "+err.Error(),
			"检查 name/mime_type/kind/data")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID,
		contracthub.MethodMediaAttachDocument, apphub.UnitMethodMediaAttachDocument, params)
	if refusal != nil {
		return nil, refusal
	}
	var result contracthub.MediaAttachDocumentResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "media.attach_document 回执非法: "+err.Error(),
			"宿主必须回 MediaAttachDocumentResult")
	}
	return &result, nil
}

func handleMediaResolveDocument(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.MediaResolveDocumentParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "media.resolve_document 参数无法解析: "+err.Error(),
			"检查 refs")
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "media.resolve_document 参数非法: "+err.Error(),
			"检查 refs")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID,
		contracthub.MethodMediaResolveDocument, apphub.UnitMethodMediaResolveDocument, params)
	if refusal != nil {
		return nil, refusal
	}
	var result []dto.ComposerDocument
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "media.resolve_document 回执非法: "+err.Error(),
			"宿主必须回 []ComposerDocument")
	}
	return &result, nil
}

func handleMediaReadDocument(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.MediaReadDocumentParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "media.read_document 参数无法解析: "+err.Error(),
			"检查 ref")
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "media.read_document 参数非法: "+err.Error(),
			"检查 ref")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID,
		contracthub.MethodMediaReadDocument, apphub.UnitMethodMediaReadDocument, params)
	if refusal != nil {
		return nil, refusal
	}
	var result dto.ComposerDocumentData
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "media.read_document 回执非法: "+err.Error(),
			"宿主必须回 ComposerDocumentData")
	}
	return &result, nil
}
