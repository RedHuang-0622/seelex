package hub

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contractport "github.com/RedHuang-0622/seelex/contract/port"
)

// ErrLogTrimmed 表示请求的起始事件序号已被 LRU 裁剪（seq_from < watermark）。
var ErrLogTrimmed = errors.New(dto.ErrCodeLogTrimmed)

// EventRangeBackend 是按闭区间读取不可变事件行与水位的存储窄口（复用 store.ReadEventRange）。
type EventRangeBackend interface {
	ReadEventRange(ctx context.Context, sessionID string, seqFrom, seqTo uint64) (lines []dto.TopologyLogLine, watermark uint64, err error)
}

// TopologyLogReader 实现 contract/port.TopologyLogReader：
// 先校验拓扑边授权（无边返 ERR_EDGE_FORBIDDEN），再校验 seqFrom >= watermark
// （已裁剪返 ERR_LOG_TRIMMED），底层复用既有只读区间读接口，支持并发调用。
type TopologyLogReader struct {
	auth    func(callerNodeID, targetSessionID string) bool
	backend EventRangeBackend
}

var _ contractport.TopologyLogReader = (*TopologyLogReader)(nil)

// NewTopologyLogReader 构造按行并发日志读取器。
func NewTopologyLogReader(auth func(callerNodeID, targetSessionID string) bool, backend EventRangeBackend) *TopologyLogReader {
	return &TopologyLogReader{auth: auth, backend: backend}
}

// ReadRange 按不可变闭区间 [seqFrom, seqTo] 拉取上游日志行。
func (r *TopologyLogReader) ReadRange(
	ctx context.Context,
	callerNodeID, sessionID string,
	seqFrom, seqTo uint64,
) (dto.ReadLogSlice, error) {
	caller := strings.TrimSpace(callerNodeID)
	target := strings.TrimSpace(sessionID)
	if caller == "" || target == "" {
		return dto.ReadLogSlice{}, ErrEdgeForbidden
	}
	if r.auth != nil && !r.auth(caller, target) {
		return dto.ReadLogSlice{}, ErrEdgeForbidden
	}
	if r.backend == nil {
		return dto.ReadLogSlice{}, errors.New("topology log reader: backend not configured")
	}
	if seqTo > 0 && seqTo < seqFrom {
		return dto.ReadLogSlice{}, fmt.Errorf("topology log reader: invalid range [%d, %d]", seqFrom, seqTo)
	}
	lines, watermark, err := r.backend.ReadEventRange(ctx, target, seqFrom, seqTo)
	if err != nil {
		return dto.ReadLogSlice{}, err
	}
	if watermark > 0 && seqFrom < watermark {
		return dto.ReadLogSlice{}, fmt.Errorf("%w: watermark=%d", ErrLogTrimmed, watermark)
	}
	if lines == nil {
		lines = []dto.TopologyLogLine{}
	}
	return dto.ReadLogSlice{
		SessionID: target,
		Watermark: watermark,
		Lines:     lines,
	}, nil
}
