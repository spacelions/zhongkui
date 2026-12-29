package process

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadEndedAndWait(t *testing.T) {
	// Missing directory behaves as no ended record yet; regular file errors.
	missingDir := filepath.Join(t.TempDir(), "nope")
	if _, ok, err := ReadEnded(missingDir, "r1"); err != nil || ok {
		t.Errorf("ReadEnded missing dir: ok=%v err=%v", ok, err)
	}
	notDir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := ReadEnded(notDir, "r1"); err == nil || ok {
		t.Errorf("ReadEnded file as dir: ok=%v err=%v", ok, err)
	}
	// An ended entry that opens but cannot be read is an error, not a record.
	endedIsDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(endedIsDir, EndedFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := ReadEnded(endedIsDir, "r1"); err == nil || ok {
		t.Errorf("ReadEnded unreadable ended: ok=%v err=%v", ok, err)
	}
	const validEnd = `"ended_at":"2026-12-27T00:00:00Z"`
	for name, content := range map[string]string{
		"oversized":     strings.Repeat("x", maxEndedBytes+1),
		"empty":         "  \n",
		"array":         "[]",
		"bad json":      "{bad",
		"unknown field": `{"run_id":"r1","exit_code":0,` + validEnd + `,"x":1}`,
		"trailing":      `{"run_id":"r1","exit_code":0,` + validEnd + `}{}`,
		"wrong run id":  `{"run_id":"other","exit_code":0,` + validEnd + `}`,
		"zero ended_at": `{"run_id":"r1","exit_code":0}`,
	} {
		dir := t.TempDir()
		if err := os.WriteFile(
			filepath.Join(dir, EndedFile), []byte(content), 0o600,
		); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := ReadEnded(dir, "r1"); err == nil || !ok {
			t.Errorf("ReadEnded(%s): ok=%v err=%v", name, ok, err)
		}
	}

	// StartSession + Release + Wait writes a valid EndedRecord.
	outDir := filepath.Join(t.TempDir(), "out")
	prog := makeFakeScript(t, "#!/bin/sh\nexit 0\n")
	p, err := StartSession(t.Context(), SessionSpec{
		RunID: "wait-1", Program: prog, Dir: t.TempDir(),
		OutputDir: outDir, Env: []string{"PATH=" + systemPath},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Release(); err != nil {
		t.Fatal(err)
	}
	if err := p.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	rec, ok, err := ReadEnded(outDir, "wait-1")
	if err != nil || !ok || rec.RunID != "wait-1" || rec.ExitCode != 0 {
		t.Fatalf("ReadEnded: rec=%+v ok=%v err=%v", rec, ok, err)
	}
}
