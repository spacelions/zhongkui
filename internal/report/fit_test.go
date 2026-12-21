package report

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFittedWhole(t *testing.T) {
	var f fitted
	f.text("build: failed")
	f.list("These commands failed:", []string{"go build ./...", "a\nb"})
	f.text("end")
	want := "build: failed\n\nThese commands failed:\n\n" +
		"```\ngo build ./...\na\nb\n```\n\nend"
	if got := f.String(summaryLimit); got != want {
		t.Errorf("String =\n%s\nwant\n%s", got, want)
	}
	// Exactly as long as the limit allows, with room for the note on
	// items not listed, which a whole list does not need.
	exact := len(want) + len(sep+notListed(2))
	if got := f.String(exact); got != want {
		t.Errorf("String(%d) =\n%s\nwant\n%s", exact, got, want)
	}
}

// TestFittedFences checks that no item can close the code block early:
// the fences are longer than any run of backticks in it, and at least
// three backticks.
func TestFittedFences(t *testing.T) {
	tests := []struct {
		items []string
		fence string
	}{
		{[]string{"a"}, "```"},
		{[]string{"a `b` c", "``d``"}, "```"},
		{[]string{"echo ```"}, "````"},
		{[]string{"a", "x `````` y", "````"}, "```````"},
	}
	for _, tt := range tests {
		var f fitted
		f.list("intro", tt.items)
		want := "intro\n\n" + tt.fence + "\n" + strings.Join(tt.items, "\n") +
			"\n" + tt.fence
		if got := f.String(summaryLimit); got != want {
			t.Errorf("String with %q =\n%s\nwant\n%s", tt.items, got, want)
		}
	}
}

func TestFittedSomeListed(t *testing.T) {
	var f fitted
	f.text("lint: failed")
	f.list("Lint found these problems:", []string{"aaaa", "bbbb", "cccc"})
	f.text("end")
	skeleton := len("lint: failed" + sep + "Lint found these problems:" +
		sep + notListed(3) + sep + "end")
	// Two items take sep, two fences of 3, two newlines and 9 bytes.
	two := skeleton + len(sep) + 6 + 2 + 9
	want := "lint: failed\n\nLint found these problems:\n\n" +
		"```\naaaa\nbbbb\n```\n\n1 not listed, for lack of room.\n\nend"
	for _, limit := range []int{two, two + 4} {
		if got := f.String(limit); got != want {
			t.Errorf("String(%d) =\n%s\nwant\n%s", limit, got, want)
		}
	}
	// One byte more fits all three.
	if got := f.String(two + 5); strings.Contains(got, "not listed") {
		t.Errorf("String(%d) =\n%s\nwant every item", two+5, got)
	}
}

// TestFittedCut checks that a first item too long to fit is cut short on
// a character boundary, and marked, whatever the room.
func TestFittedCut(t *testing.T) {
	item := "a.go:1: lll: " + strings.Repeat("中文", 20)
	for limit := 120; limit < 160; limit++ {
		var f fitted
		f.text("lint: failed")
		f.list("Lint found these problems:", []string{item, "b.go:2: lll: x"})
		got := f.String(limit)
		if len(got) > limit || !utf8.ValidString(got) {
			t.Fatalf("String(%d) = %q: %d bytes, valid UTF-8 %v", limit, got,
				len(got), utf8.ValidString(got))
		}
		start := "lint: failed\n\nLint found these problems:\n\n```\n"
		end := "\n```\n\n" + cutNote + "\n\n1 not listed, for lack of room."
		short, ok := strings.CutPrefix(got, start)
		if ok {
			short, ok = strings.CutSuffix(short, end)
		}
		if !ok || short == "" || !strings.HasPrefix(item, short) ||
			short == item {
			t.Fatalf("String(%d) =\n%s\nwant the first item cut short", limit,
				got)
		}
		// Cut no shorter than needed: one character more would not fit.
		next := item[:len(short)+len(string([]rune(item[len(short):])[0]))]
		if len(got)+len(next)-len(short) <= limit {
			t.Errorf("String(%d) cut the item to %q, when %q fits", limit,
				short, next)
		}
	}
}

// TestFittedCutBackticks checks that the fences of a cut item grow with
// the backticks that the cut keeps, and no more.
func TestFittedCutBackticks(t *testing.T) {
	var f fitted
	f.list("i", []string{strings.Repeat("`", 100)})
	skeleton := len("i" + sep + notListed(1))
	// The block takes what the cut note and two separators leave: a run of
	// n backticks takes 2*max(3, n+1)+2+n bytes, 10 for 2 and 13 for 3.
	for _, tt := range []struct {
		room int
		want string
	}{
		{12, "```\n``\n```"},
		{13, "````\n```\n````"},
	} {
		limit := skeleton + 2*len(sep) + len(cutNote) + tt.room
		want := "i\n\n" + tt.want + sep + cutNote
		if got := f.String(limit); got != want {
			t.Errorf("String(%d) = %q, want %q", limit, got, want)
		}
	}
}

// TestFittedNoRoom checks that a list with no room left lists none of its
// items, and says how many it leaves out, while the rest still appears.
func TestFittedNoRoom(t *testing.T) {
	var f fitted
	f.list("first:", []string{strings.Repeat("x", 1000)})
	f.list("second:", []string{"a", "b"})
	f.text("end")
	limit := 200
	got := f.String(limit)
	want := "\n\nsecond:\n\n2 not listed, for lack of room.\n\nend"
	if len(got) > limit || !strings.HasSuffix(got, want) {
		t.Errorf("String(%d) = %q (%d bytes), want it to end in %q", limit,
			got, len(got), want)
	}
	// With too little room for the cut note, the first lists nothing
	// either, and leaves the room to the second.
	limit = len("first:"+sep+notListed(1)+sep+"second:"+sep+notListed(2)+
		sep+"end") + 30
	want = "first:\n\n1 not listed, for lack of room.\n\nsecond:\n\n" +
		"```\na\nb\n```\n\nend"
	if got := f.String(limit); got != want {
		t.Errorf("String(%d) = %q, want %q", limit, got, want)
	}
}

// TestFittedLimit checks that, whatever the limit, the text stays within
// it, is valid UTF-8, and keeps its skeleton whole.
func TestFittedLimit(t *testing.T) {
	var findings []string
	for i := range 40 {
		findings = append(findings,
			strings.Repeat("问题", i%7)+"\n    第二行 ```"+strings.Repeat("`", i%5))
	}
	var f fitted
	f.text("build: passed")
	f.text("lint: failed")
	f.list("Lint found these problems:", findings)
	f.list("These files hold no result that zk can read:",
		[]string{"bad\xff.json: not JSON", "x.json: " + strings.Repeat("é", 300)})
	f.text("Not verified yet:")
	f.text("- coverage")
	whole := f.String(summaryLimit)
	for limit := f.skeleton(); limit <= len(whole)+100; limit++ {
		got := f.String(limit)
		if len(got) > limit || !utf8.ValidString(got) {
			t.Fatalf("String(%d): %d bytes, valid UTF-8 %v", limit, len(got),
				utf8.ValidString(got))
		}
		for _, s := range []string{
			"build: passed\n\nlint: failed\n\nLint found these problems:",
			"\n\nThese files hold no result that zk can read:",
			"\n\nNot verified yet:\n\n- coverage",
		} {
			if !strings.Contains(got, s) {
				t.Fatalf("String(%d) = %q, want it to hold %q", limit, got, s)
			}
		}
	}
	if !strings.Contains(whole, "bad\uFFFD.json: not JSON") {
		t.Errorf("String kept bytes that are not UTF-8:\n%q", whole)
	}
}
