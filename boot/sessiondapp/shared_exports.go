package sessiondapp

import (
	"io"

	"github.com/RedHuang-0622/seelex/boot/shared"
)

type Health = shared.Health

func NewHealth(binary, version string, ready bool, notes ...string) Health {
	return shared.NewHealth(binary, version, ready, notes...)
}

func WriteVersion(w io.Writer, version string) error {
	return shared.WriteVersion(w, version)
}
