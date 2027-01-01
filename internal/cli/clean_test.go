package cli

import "testing"

// TestLine checks that line drops whole escape sequences, the control and
// format characters left, and line breaks, and leaves printable text as it is.
func TestLine(t *testing.T) {
	for text, want := range map[string]string{
		"\x1b[1;31mred\x1b[0m plain":                   "red plain",
		"a\x1b[?25lb\x1b[2 qc":                         "abc",
		"\x1b]0;a title\x07text":                       "text",
		"\x1b]8;;https://x.y/\x1b\\link\x1b]8;;\x1b\\": "link",
		"ok\x1b[31": "ok",
		"ok\x1b]0;a title that never ends\nzk: x": "ok",
		"ok\x1b]0;an ESC that is no end\x1b[0m":   "ok",
		"a\x1bcb\x1b7c":                           "abc",
		"end\x1b":                                 "end",
		"rate limit\x1b exceeded":                 "rate limit exceeded",
		"a\x07b\rc\nd\te\u202ef\u009bg":           "abc d efg",
		"Ünïcode [31m ~ text":                     "Ünïcode [31m ~ text",
	} {
		if got := line(text); got != want {
			t.Errorf("line(%q) = %q, want %q", text, got, want)
		}
	}
}
