//go:build windows

package hubwire_test

import (
	"os"
	"testing"

	"github.com/RedHuang-0622/seelex/internal/hubwire"
)

func TestSplitDuplexSeparatesWindowsHandles(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "hubwire-split-*")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	readSide, writeSide, extra, err := hubwire.SplitDuplex(file)
	if err != nil {
		t.Fatalf("SplitDuplex: %v", err)
	}
	if extra == nil {
		t.Fatal("Windows SplitDuplex 没有返回复制句柄")
	}
	defer extra.Close()
	writeFile, ok := writeSide.(*os.File)
	if !ok {
		t.Fatalf("write side = %T, want *os.File", writeSide)
	}
	if readFile, ok := readSide.(*os.File); !ok || readFile.Fd() == writeFile.Fd() {
		t.Fatalf("read/write 仍共用同一句柄：read=%v write=%v", readSide, writeSide)
	}
}
