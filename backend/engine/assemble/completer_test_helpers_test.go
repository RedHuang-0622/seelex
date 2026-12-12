package assemble

import (
	"context"

	"github.com/RedHuang-0622/Seele/types"
)

// failingCompleter 是一个总是返回同一错误的补全器（失败臂用例的基础件）。
type failingCompleter struct {
	err error
}

func (f *failingCompleter) Complete(context.Context, []types.Message, []types.Tool) (types.Message, error) {
	return types.Message{}, f.err
}
