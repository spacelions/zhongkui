package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/ai"
	"github.com/spacelions/zhongkui/internal/ai/agy"
	"github.com/spacelions/zhongkui/internal/check/form"
	"github.com/spacelions/zhongkui/internal/runner"
)

func TestDashboardGateCommand(t *testing.T) {
	dir := t.TempDir()
	checkout := filepath.Join(dir, "checkout")
	material := filepath.Join(dir, "material")
	for _, d := range []string{checkout, material} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(checkout, "a.go")
	if err := os.WriteFile(file, []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	policy := runner.GatePolicy{
		RunID:       "r1",
		Vendor:      "gemini",
		CheckoutDir: checkout,
		MaterialDir: material,
		TryScript:   filepath.Join(dir, "try.sh"),
		ResultFile:  filepath.Join(dir, "result.json"),
		Form: form.Spec{
			Form:     form.SecurityReview,
			Version:  form.Version,
			Reviewer: "Gemini",
			Round:    1,
		},
	}
	rawPolicy, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	policyPath := filepath.Join(dir, "gate.json")
	if err := os.WriteFile(policyPath, rawPolicy, 0o600); err != nil {
		t.Fatal(err)
	}

	gate := runner.NewGate(ai.NewRegistry(agy.New()).Reply).Evaluate
	req := `{"hookEventName":"PreToolUse","toolCall":{"name":"read_file",` +
		`"args":{"Path":"` + file + `"}}}`
	var stdout, stderr bytes.Buffer
	err = Execute(t.Context(), Options{
		Args:   []string{"dashboard", "gate", policyPath},
		Stdin:  strings.NewReader(req),
		Stdout: &stdout,
		Stderr: &stderr,
		Gate:   gate,
	})
	if err != nil || strings.TrimSpace(stdout.String()) != `{"decision":"allow"}` {
		t.Fatalf("gate allow: stdout=%q err=%v", stdout.String(), err)
	}

	// Hidden from help.
	stdout.Reset()
	err = Execute(t.Context(), Options{
		Args:   []string{"dashboard", "--help"},
		Stdout: &stdout,
		Stderr: &stderr,
	})
	if err != nil || strings.Contains(stdout.String(), "gate") {
		t.Fatalf("dashboard --help exposed gate: %q, %v", stdout.String(), err)
	}

	// Missing policy returns a cleaned single-line error and writes no stdout.
	stdout.Reset()
	badPath := filepath.Join(dir, "missing\nforged")
	err = Execute(t.Context(), Options{
		Args:   []string{"dashboard", "gate", badPath},
		Stdin:  strings.NewReader(req),
		Stdout: &stdout,
		Stderr: &stderr,
		Gate:   gate,
	})
	if err == nil || strings.Contains(err.Error(), "\n") || stdout.Len() != 0 {
		t.Fatalf("missing policy: stdout=%q err=%v", stdout.String(), err)
	}

	// Nil Gate returns an error without panicking.
	stdout.Reset()
	err = Execute(t.Context(), Options{
		Args:   []string{"dashboard", "gate", policyPath},
		Stdin:  strings.NewReader(req),
		Stdout: &stdout,
		Stderr: &stderr,
	})
	if err == nil || err.Error() != "gate is not configured" || stdout.Len() != 0 {
		t.Fatalf("nil gate: stdout=%q err=%v", stdout.String(), err)
	}
}
