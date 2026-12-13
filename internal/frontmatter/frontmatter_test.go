package frontmatter

import (
	"bytes"
	"strings"
	"testing"
	"unsafe"
)

func TestParseWithAndWithoutFrontmatter(t *testing.T) {
	var meta struct {
		Name string `yaml:"name"`
	}
	body, err := Parse([]byte("---\r\nname: test\r\n---\r\n# Body\r\n"), &meta)
	if err != nil || meta.Name != "test" || body != "# Body\n" {
		t.Fatalf("meta=%#v body=%q err=%v", meta, body, err)
	}
	body, err = Parse([]byte("# Plain\n"), &meta)
	if err != nil || body != "# Plain\n" {
		t.Fatalf("plain body=%q err=%v", body, err)
	}
}

func TestParseRejectsInvalidFrontmatter(t *testing.T) {
	var meta map[string]interface{}
	if _, err := Parse([]byte("---\nname: [\n---\nbody\n"), &meta); err == nil {
		t.Fatal("invalid YAML should fail")
	}
	if _, err := Parse([]byte("---\nname: test\n"), &meta); err == nil {
		t.Fatal("missing delimiter should fail")
	}
}

func TestParseDoesNotPinInputBufferAndMatchesParseBytes(t *testing.T) {
	largeHeader := "---\nname: big\npadding: " + strings.Repeat("a", 64*1024) + "\n---\n"
	wantBody := "small body"
	raw := []byte(largeHeader + wantBody)

	var meta struct {
		Name string `yaml:"name"`
	}
	body, err := Parse(raw, &meta)
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	if meta.Name != "big" || body != wantBody {
		t.Fatalf("meta=%#v body=%q", meta, body)
	}

	rawStart := uintptr(unsafe.Pointer(unsafe.SliceData(raw)))
	rawEnd := rawStart + uintptr(len(raw))
	bodyPtr := uintptr(unsafe.Pointer(unsafe.StringData(body)))
	if bodyPtr >= rawStart && bodyPtr < rawEnd {
		t.Fatalf("Parse body pins input buffer (raw=[%#x,%#x), body=%#x)", rawStart, rawEnd, bodyPtr)
	}

	var meta2 struct {
		Name string `yaml:"name"`
	}
	bodyBytes, err := ParseBytes(raw, &meta2)
	if err != nil {
		t.Fatalf("ParseBytes error: %v", err)
	}
	if meta2.Name != "big" || !bytes.Equal(bodyBytes, []byte(wantBody)) {
		t.Fatalf("ParseBytes meta=%#v body=%q", meta2, string(bodyBytes))
	}

	emptyBody, err := Parse([]byte("---\nname: empty\n---\n"), nil)
	if err != nil || emptyBody != "" {
		t.Fatalf("empty body=%q err=%v", emptyBody, err)
	}
}
