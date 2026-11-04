package hubapp

import (
	"io"

	"github.com/RedHuang-0622/seelex/boot/shared"
)

type Health = shared.Health

var ErrRuntimeNotWired = shared.ErrRuntimeNotWired

func WriteVersion(w io.Writer, version string) error {
	return shared.WriteVersion(w, version)
}
