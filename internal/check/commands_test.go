package check

import (
	"slices"
	"testing"

	"github.com/spacelions/zhongkui/internal/report"
)

func TestCommands(t *testing.T) {
	ran := []report.Command{
		{Key: "build", Line: "a", Output: "error: it only looks bad\n"},
		{Key: "test", Line: "b", ExitCode: 1},
		{Key: "security", Line: "c"},
		// A signal ended it.
		{Key: "security", Line: "d", ExitCode: -1, Output: "killed\n"},
		{Key: "security", Line: "e", ExitCode: 127},
	}
	want := []report.Command{ran[1], ran[3], ran[4]}
	if got := Commands(ran); !slices.Equal(got, want) {
		t.Errorf("Commands = %+v, want %+v", got, want)
	}
	if got := Commands(ran[:1]); len(got) != 0 {
		t.Errorf("Commands(%+v) = %+v, want nothing", ran[:1], got)
	}
}
