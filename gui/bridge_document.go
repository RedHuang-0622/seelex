package gui

// bridge_document.go —— 输入框文档附件的桥面（xlsx / docx / pptx / pdf / csv / txt）。
//
// 与 composer_media.go（图片）的分工：图片是"模型直接看"的随图通道，文档是
// "进解析任务"的附件；两者共用会话媒体分区的落盘实现（owner 都是
// backend/tool/io/media 的 SessionMedia），但 DTO、上限与前端卡片各自独立。
//
// 桥面只做两件事：把 wire 上的 base64 解成字节、把请求交给媒体面。格式判据
// （dto.DocumentFormatOf）与分档上限（表格 32 MiB / 文档 100 MiB）都在领域侧
// 唯一实现，这里不复制"能读哪些格式"的白名单。
//
// 32 MiB 传输上限是**桥面**的边界，不是文档域的上限：一次 Wails 调用把
// 一百多 MiB 的 payload 拉进后端解码，代价与收益不成比例；超大文档应该走
// 分片传输路径（driver/hubclient），而不是整份 JSON 过桥。所以这里宁可显式
// 拒绝，也不"先解出来再被宿主拒"。

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// composerDocumentHardLimit 是输入框接受单份文档的字节上限（两条入口共用：
// 文件选择器的 base64 通道与原生拖放/选择的路径通道）。
//
// 与 composerImageHardLimit 同值但语义不同：图片上限挡的是"一张图"，文档上限
// 挡的是"一次整份进输入框"——文档域自己还有 32/100 MiB 的分档摄入上限，但
// 输入框这条链统一按 32 MiB 收口，避免同一份文件换种拖法就有两种结论。
const composerDocumentHardLimit = 32 << 20

// AttachComposerDocument 收下用户从文件选择器附进输入框的一份文档。
//
// dataBase64 是 wire 编码（渲染层传不了裸字节）：解码只发生在这一层，领域只认
// 字节。返回的 ComposerDocument 是前端文档卡与随消息引用（ref）的凭据；
// 文件位置不回渲染层。
func (bridge *Bridge) AttachComposerDocument(sessionID, name, mimeType, dataBase64 string) (dto.ComposerDocument, error) {
	media := bridge.composerMedia()
	if media == nil {
		return dto.ComposerDocument{}, fmt.Errorf("文档附件未装配（当前宿主不支持）")
	}
	data, err := decodeComposerDocument(dataBase64)
	if err != nil {
		return dto.ComposerDocument{}, err
	}
	return media.AttachUserDocument(bridge.requestContext(), dto.ComposerDocumentRequest{
		SessionID: sessionID,
		Name:      name,
		MimeType:  mimeType,
		Kind:      dto.ComposerDocumentKind,
		Data:      data,
	})
}

// decodeComposerDocument 解码 wire 上的文档正文：去空白、严格 base64，空内容与
// 超过 32 MiB 的 payload 在解码前/后各挡一次。
//
// 与 decodeComposerImage 刻意不并：图片来自 canvas / 剪贴板，常见 `data:` URL
// 前缀与换行（那份解码器要容忍它们）；文档来自文件选择器，传的是裸 base64，
// 两者的容错面、错误文案主语与上限都不同，合并只会让"图片容错"悄悄改变文档
// 入口的接受面。
func decodeComposerDocument(raw string) ([]byte, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return nil, fmt.Errorf("文档内容为空")
	}
	value = strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\n', '\r':
			return -1
		}
		return r
	}, value)
	// 长度先于解码判一次：base64 膨胀 4/3，先用编码长度挡掉明显过大的 payload。
	if len(value) > composerDocumentHardLimit/3*4+8 {
		return nil, fmt.Errorf("文档过大：超过 %d 字节上限", composerDocumentHardLimit)
	}
	data, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return nil, fmt.Errorf("文档 base64 解码失败：%w", err)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("文档内容为空")
	}
	if len(data) > composerDocumentHardLimit {
		return nil, fmt.Errorf("文档过大：%d > %d 字节", len(data), composerDocumentHardLimit)
	}
	return data, nil
}
