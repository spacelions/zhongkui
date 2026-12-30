package ai

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type stubAdapter struct {
	name      string
	prepareFn func(Assignment) (Program, error)
	replyFn   func(string, []byte, func(ToolUse) Decision) ([]byte, error)
	reportFn  func(string, string) (Report, error)
}

func (s stubAdapter) Name() string { return s.name }

func (s stubAdapter) Prepare(a Assignment) (Program, error) {
	return s.prepareFn(a)
}

func (s stubAdapter) Reply(
	home string, raw []byte, decide func(ToolUse) Decision,
) ([]byte, error) {
	return s.replyFn(home, raw, decide)
}

func (s stubAdapter) ReadReport(outputDir, fileName string) (Report, error) {
	return s.reportFn(outputDir, fileName)
}

func TestRegistryRoutesAndFailsClosed(t *testing.T) {
	// Zero Registry rejects every vendor with ErrVendor.
	var zero Registry
	if _, err := zero.Prepare(Assignment{Vendor: "alpha"}); !errors.Is(err, ErrVendor) {
		t.Errorf("zero Prepare = %v, want ErrVendor", err)
	}
	if _, err := zero.Reply("alpha", "", nil, func(ToolUse) Decision {
		return Decision{Kind: DecisionAllow}
	}); !errors.Is(err, ErrVendor) {
		t.Errorf("zero Reply = %v, want ErrVendor", err)
	}
	if _, err := zero.ReadReport("alpha", "", "out.json"); !errors.Is(err, ErrVendor) {
		t.Errorf("zero ReadReport = %v, want ErrVendor", err)
	}

	stub := stubAdapter{
		name: "  alpha  ",
		prepareFn: func(a Assignment) (Program, error) {
			return Program{Path: "/bin/alpha", Args: []string{a.Model}}, nil
		},
		replyFn: func(home string, raw []byte, decide func(ToolUse) Decision) ([]byte, error) {
			dec := decide(ToolUse{Kind: ToolRead, Path: filepath.Join(home, string(raw))})
			return []byte(dec.Kind), nil
		},
		reportFn: func(outputDir, fileName string) (Report, error) {
			return Report{
				Done:    true,
				Session: filepath.Join(outputDir, fileName),
				Result:  json.RawMessage(`{"ok":true}`),
			}, nil
		},
	}
	reg := NewRegistry(nil, stubAdapter{name: "   "}, stub)

	// All three narrow interfaces accept Registry.
	var (
		prep Preparer  = reg
		resp Responder = reg
		rep  Reporter  = reg
	)

	// Blank, padded, or unknown vendor names fail with ErrVendor.
	for _, bad := range []string{"", "   ", "beta", " alpha "} {
		if _, err := prep.Prepare(Assignment{Vendor: bad}); !errors.Is(err, ErrVendor) {
			t.Errorf("Prepare(%q) = %v, want ErrVendor", bad, err)
		}
		if _, err := resp.Reply(bad, "", nil, func(ToolUse) Decision {
			return Decision{Kind: DecisionAllow}
		}); !errors.Is(err, ErrVendor) {
			t.Errorf("Reply(%q) = %v, want ErrVendor", bad, err)
		}
		if _, err := rep.ReadReport(bad, "/dir", "out.json"); !errors.Is(err, ErrVendor) {
			t.Errorf("ReadReport(%q) = %v, want ErrVendor", bad, err)
		}
	}

	if _, err := resp.Reply("alpha", "/home", []byte("f"), nil); err == nil {
		t.Error("Reply(nil callback) succeeded")
	}

	gotProg, err := prep.Prepare(Assignment{Vendor: "alpha", Model: "m1"})
	if err != nil || gotProg.Path != "/bin/alpha" || len(gotProg.Args) != 1 || gotProg.Args[0] != "m1" {
		t.Fatalf("Prepare = %+v, %v", gotProg, err)
	}
	var seenPath string
	gotReply, err := resp.Reply("alpha", "/home", []byte("doc.md"), func(u ToolUse) Decision {
		seenPath = u.Path
		return Decision{Kind: DecisionAllow}
	})
	if err != nil || string(gotReply) != "allow" || seenPath != "/home/doc.md" {
		t.Fatalf("Reply = %q (seen=%q), %v", gotReply, seenPath, err)
	}
	gotRep, err := rep.ReadReport("alpha", "/logs", "out.json")
	if err != nil || !gotRep.Done || gotRep.Session != "/logs/out.json" {
		t.Fatalf("ReadReport = %+v, %v", gotRep, err)
	}
}

func TestPathAndQuoteHelpers(t *testing.T) {
	for _, good := range []string{"/a", "/usr/bin/tool", "/dir with 'q'/x"} {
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
