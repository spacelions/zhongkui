// clean.go cleans text that others wrote, such as a title from Linear or an
// error that repeats it, before zk prints it, so that it can neither steer
// the terminal nor pass for a line of zk's own.

package cli

import (
	"regexp"
	"strings"
	"unicode"
)

// escape matches a whole escape sequence: a CSI, ESC [ with its parameter
// and intermediate bytes and one final byte; an OSC, ESC ] ended by BEL or by
// ESC \; or ESC and one byte from 0 to ~. A CSI or OSC left unterminated runs
// to the end of the text, and an ESC that starts none of these is matched
// alone.
var escape = regexp.MustCompile(
	`\x1b(?:\[[0-?]*[ -/]*(?:[@-~]|(?s:.*))` +
		`|\](?:[^\x07\x1b]*(?:\x07|\x1b\\)|(?s:.*))|[0-~]?)`,
)

// block returns text without escape sequences and without the control and
// format characters, which can steer a terminal, but for the line ends; a tab
// becomes a space, so it makes no column.
func block(text string) string {
	text = escape.ReplaceAllLiteralString(text, "")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t':
			return ' '
		case r != '\n' && (unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r)):
			return -1
		}
		return r
	}, text)
}

// line returns block's text as one line, so it cannot pass for a line of zk's
// own.
func line(text string) string {
	return strings.ReplaceAll(block(text), "\n", " ")
}
