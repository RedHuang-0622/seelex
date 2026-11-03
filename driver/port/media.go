package port

// media.go —— 输入框图片附件面（owner：`backend/tool/io/media` 的 SessionMedia，
// 经组合根以 `Runtime.ComposerMedia` 注入；板侧 unit：mediaunit）。
//
// 四格都是**用户动作或它们的只读配套**：把拖拽/粘贴进来的图片落进会话媒体分区并挂进
// 下一次请求随图（模型因此真的看见这张图）、给出原图位置让系统默认查看器打开、把输入框
// 里那几个 ref 解析成"这条消息带了哪几张图"（提交时写进用户消息），以及按 ref 读回字节
// 让对话区画出缩略图。四件事都不过权限档位——用户自己按下的动作不是主代理动作
// （与文件保存同一条口径）。
//
// 跨进程形态（plan §1 第 29 行）：手机端是**主场景**，所以这四条必须过界；但
// **不许 base64 一把梭**——`media.attach` / `media.read` 要带大小上限与流式。
// 形状来源：`gui/dependencies.go` 的同名接口（D2）。

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// ComposerMedia 是「输入框图片附件」的唯一 owner 面。
//
// 形状由消费方声明：媒体域不需要认识任何前端，它只要在结构上满足这几格，
// 装配处的赋值语句本身就是编译期断言。
type ComposerMedia interface {
	AttachUserImage(ctx context.Context, request dto.ComposerImageRequest) (dto.ComposerImage, error)
	MediaFilePath(ctx context.Context, sessionID, ref string) (string, error)
	// ResolveUserImages 把一个会话里已落盘的图片 ref 解析成展示元数据；ref 不在
	// 该会话分区里就报错（提交不许把打不开的图写进消息）。
	ResolveUserImages(ctx context.Context, sessionID string, refs []string) ([]dto.ComposerImage, error)
	// ReadUserImage 读回一张已落盘图片的字节（渲染层缩略图；路径不回渲染层）。
	ReadUserImage(ctx context.Context, sessionID, ref string) (dto.ComposerImageData, error)
}

// —— 线上现状（wi-m4-rest-faces 记账，台账 = `driver/hubclient/rest_faces.go` 的
// `ComposerMedia` 一格）——
//
// 三处对照：端口在此（4 方法）；板侧 `methodHandlers` 里没有 `media.*`、契约里也没有
// → **mono 专有、待 W4**（`test/driver_ports_grade_test.go` 记 `portNextBatch`）。
// plan §3 留的线上形状是 `media.{attach,resolve,read}`——4 格 → 3 条：**`MediaFilePath` 不上线**，
// 把主机绝对路径下发到另一台设备没有意义（渲染层要的是 `ReadUserImage` 的字节，
// 本文件该方法的注释已写"路径不回渲染层"）。
// 接线时的硬约束（不是建议）：带大小上限与流式，不许 base64 一把梭。
// 判据见 `test/driver_rest_faces_test.go`（同一套五件事）。
