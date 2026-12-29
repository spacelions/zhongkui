package ai

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOutputSucceeded(t *testing.T) {
	if !(Output{Status: "SUCCESS"}).Succeeded() {
		t.Error("clean SUCCESS output reported false")
	}
	for name, out := range map[string]Output{
		"empty":        {},
		"error status": {Status: "ERROR"},
		"with error":   {Status: "SUCCESS", Error: "quota"},
	} {
		if out.Succeeded() {
			t.Errorf("%s unexpectedly reported Succeeded", name)
		}
	}
}

func TestPathAndQuoteHelpers(t *testing.T) {
	for _, good := range []string{"/a", "/usr/bin/agy", "/dir with 'q'/x"} {
		if !ValidAbsPath(good) {
			t.Errorf("ValidAbsPath(%q) = false, want true", good)
		}
	}
	for _, bad := range []string{
		"", "/", "rel/path", "/a\x00b", "/a\nb", "/a\rb",
	} {
		if ValidAbsPath(bad) {
			t.Errorf("ValidAbsPath(%q) = true, want false", bad)
		}
	}

	if got := QuotePOSIX("echo 'hi' $(id)"); got != `'echo '\''hi'\'' $(id)'` {
		t.Errorf("QuotePOSIX = %q", got)
	}

	got := BuildPath("/opt/bin", []string{"", "/opt/bin", "/usr/bin", "/extra"})
	want := "/opt/bin:/usr/bin:/extra:/bin:/usr/sbin:/sbin"
	if got != want {
		t.Errorf("BuildPath = %q, want %q", got, want)
	}
}

func TestReadPrivateFileAndDecodeOneObject(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(dir, "sample.json"), []byte(`{"name":"ok"}`), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	data, err := ReadPrivateFile(dir, "sample.json", 64)
	if err != nil || string(data) != `{"name":"ok"}` {
		t.Fatalf("ReadPrivateFile = %q, %v", data, err)
	}
	if _, err := ReadPrivateFile(
		filepath.Join(dir, "missing-dir"), "sample.json", 64,
	); err == nil {
		t.Error("ReadPrivateFile succeeded on missing dir")
	}
	if _, err := ReadPrivateFile(dir, "missing.json", 64); err == nil {
		t.Error("ReadPrivateFile succeeded on missing file")
	}

	type sample struct {
		Name string `json:"name"`
	}
	got, err := DecodeOneObject[sample]([]byte(`{"name":"ok","x":1}`), 64, false)
	if err != nil || got.Name != "ok" {
		t.Fatalf("non-strict DecodeOneObject = %+v, %v", got, err)
	}
	if _, err := DecodeOneObject[sample](
		[]byte(`{"name":"ok","x":1}`), 64, true,
	); err == nil {
		t.Error("strict DecodeOneObject accepted unknown field")
	}
	for name, raw := range map[string][]byte{
		"oversized": []byte(strings.Repeat(" ", 65)),
		"empty":     []byte("   "),
		"array":     []byte("[]"),
		"bad json":  []byte("{broken"),
		"trailing":  []byte(`{"name":"ok"}{}`),
	} {
		if _, err := DecodeOneObject[sample](raw, 64, false); err == nil {
			t.Errorf("DecodeOneObject(%s) unexpectedly succeeded", name)
		}
	}
}
