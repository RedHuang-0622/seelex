package dto

// MediaAsset 是一次媒体写入请求（工具层与媒体域共用零依赖形状，避免 media 反向依赖 computer）。
type MediaAsset struct {
	// Name 是原始文件名（落盘只取 basename）。
	Name string
	// MimeType 是内容类型，截图固定 image/png。
	MimeType string
	// Kind 是来源标记，截图固定 screenshot（仅用于溯源展示）。
	Kind string
	// Data 是二进制原文（PNG 或文档字节）。
	Data []byte
	// Width/Height 是像素尺寸。
	Width  int
	Height int
	// Scale 是相对原截取区域的缩放系数（1 = 未缩放）。
	Scale float64
}

// StoredMedia 是一条已落盘媒体资产的引用（store.MediaRef 的窄投影）。
type StoredMedia struct {
	Ref   string
	Hash  string
	Bytes int
	Name  string
}

// PendingImage 是「下一次模型请求随图」的载荷：媒体域适配为 imageattach.Attachment。
type PendingImage struct {
	Ref      string
	Label    string
	Data     []byte
	MimeType string
	Name     string
	Width    int
	Height   int
}
