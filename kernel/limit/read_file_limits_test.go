package limit

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadFileMaxBytesDefaultsAndLoad(t *testing.T) {
	const wantDefault = int64(1 << 20)
	if got := DefaultLimits().ReadFileMaxBytes; got != wantDefault {
		t.Fatalf("DefaultLimits().ReadFileMaxBytes = %d, want %d", got, wantDefault)
	}
	if got := (Limits{}).WithDefaults().ReadFileMaxBytes; got != wantDefault {
		t.Fatalf("WithDefaults().ReadFileMaxBytes = %d, want %d", got, wantDefault)
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "seelex.yaml")
	if err := os.WriteFile(cfgPath, []byte("limits:\n  read_file_max_bytes: 262144\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadLimits(cfgPath)
	if err != nil {
		t.Fatalf("LoadLimits valid: %v", err)
	}
	if loaded.ReadFileMaxBytes != 262144 {
		t.Fatalf("loaded.ReadFileMaxBytes = %d, want 262144", loaded.ReadFileMaxBytes)
	}

	negPath := filepath.Join(dir, "seelex-neg.yaml")
	if err := os.WriteFile(negPath, []byte("limits:\n  read_file_max_bytes: -1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadLimits(negPath); err == nil {
		t.Fatal("LoadLimits must reject negative read_file_max_bytes")
	}
}
