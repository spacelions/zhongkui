package report

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// summaryLimit is the most bytes, in UTF-8, that GitHub takes in a check
// run's summary. It refuses a longer one instead of cutting it.
const summaryLimit = 65535

// sep separates the paragraphs of a fitted text: a blank line.
const sep = "\n\n"

// cutNote follows a list whose one item is cut short.
const cutNote = "Cut short: too long to list whole."

// fitted is a text in Markdown, made of paragraphs, that String keeps
// within a byte limit. Plain paragraphs, which text adds, always appear
// whole: they are the skeleton. So are the intros of lists, which list
// adds, and room for each list's note on items not listed. The items of
// the lists share what room the skeleton leaves, list by list in order.
type fitted struct {
	paras []para
}

// para is a paragraph of a fitted text: plain text, or a list's intro
// followed by its items.
type para struct {
	text  string
	items []string
}

// text adds a paragraph of plain text.
func (f *fitted) text(s string) {
	f.paras = append(f.paras, para{text: s})
}

// list adds a paragraph that introduces items, one or more, and the
// items. Bytes that are not valid UTF-8 in an item become U+FFFD, so the
// text is valid UTF-8 and its length is what GitHub counts.
func (f *fitted) list(intro string, items []string) {
	valid := make([]string, 0, len(items))
	for _, item := range items {
		valid = append(valid, strings.ToValidUTF8(item, "\uFFFD"))
	}
	f.paras = append(f.paras, para{text: intro, items: valid})
}

// String returns the text in at most limit bytes, the paragraphs separated
// by blank lines. After its intro, each list holds as many of its items as
// fit, in a code block, and then a note that says how many are not
// listed, if any. When not even a list's first item fits whole, it is cut
// short, on a character boundary, and a note says so. A list that has no
// room for any of its first item lists none. The skeleton must fit within
// limit.
func (f fitted) String(limit int) string {
	room := limit - f.skeleton()
	var b strings.Builder
	for i, p := range f.paras {
		if i > 0 {
			b.WriteString(sep)
		}
		b.WriteString(p.text)
		if len(p.items) > 0 {
			room -= writeItems(&b, p.items, room)
		}
	}
	return b.String()
}

// skeleton returns the bytes that the text takes whatever its lists hold:
// every paragraph and the separators between them, and for each list the
// note on items not listed, as long as it can be.
func (f fitted) skeleton() int {
	n := 0
	for i, p := range f.paras {
		if i > 0 {
			n += len(sep)
		}
		n += len(p.text)
		if len(p.items) > 0 {
			n += len(sep) + len(notListed(len(p.items)))
		}
	}
	return n
}

// notListed is the note that n items are not listed.
func notListed(n int) string {
	return strconv.Itoa(n) + " not listed, for lack of room."
}

// writeItems writes to b, after the paragraph before them, as many of
// items as fit in room bytes, in a code block, with the notes that follow
// it. It returns the bytes it took from room: all but those of the note
// on items not listed, which the skeleton holds.
func writeItems(b *strings.Builder, items []string, room int) int {
	n, block, cut := fit(items, room)
	used := 0
	if n > 0 {
		b.WriteString(sep + block)
		used += len(sep + block)
	}
	if cut {
		b.WriteString(sep + cutNote)
		used += len(sep + cutNote)
	}
	if n < len(items) {
		b.WriteString(sep + notListed(len(items)-n))
	}
	return used
}

// fit returns how many of items, from the first, fit whole in a code
// block that takes at most room bytes with the separator before it, and
// that block. When not even the first fits, it cuts the first short, with
// room left for the note that says so, and reports that it did. When none
// of the first fits either, it returns none.
func fit(items []string, room int) (int, string, bool) {
	// What the first n items take in the block: their bytes with a newline
	// between each two, and their longest run of backticks.
	n, size, run := 0, 0, 0
	for _, item := range items {
		s, r := size+len(item), max(run, backticks(item))
		if n > 0 {
			s++
		}
		if len(sep)+blockSize(s, r) > room {
			break
		}
		n, size, run = n+1, s, r
	}
	if n > 0 {
		return n, codeBlock(items[:n]), false
	}
	short := cut(items[0], room-len(sep)-len(sep)-len(cutNote))
	if short == "" {
		return 0, "", false
	}
	return 1, codeBlock([]string{short}), true
}

// cut returns the longest start of item, ending on a character boundary,
// that fits in a code block of at most room bytes, or "" when none does.
func cut(item string, room int) string {
	// A longer start never takes fewer bytes, so search for the longest
	// that fits.
	lo, hi := 0, len(item)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if blockSize(mid, backticks(item[:mid])) <= room {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	for lo > 0 && lo < len(item) && !utf8.RuneStart(item[lo]) {
		lo--
	}
	return item[:lo]
}

// codeBlock returns items in a Markdown code block, one after another,
// each on lines of its own. Its fences are a run of backticks longer than
// any in the items, and at least three, so no item closes the block.
func codeBlock(items []string) string {
	content := strings.Join(items, "\n")
	fence := strings.Repeat("`", fenceSize(backticks(content)))
	return fence + "\n" + content + "\n" + fence
}

// blockSize returns the bytes that a code block takes when what it holds
// takes size bytes and its longest run of backticks is run long: two
// fences and two newlines more.
func blockSize(size, run int) int {
	return 2*fenceSize(run) + 2 + size
}

// fenceSize returns the length of the fences of a code block whose longest
// run of backticks is run long.
func fenceSize(run int) int {
	return max(3, run+1)
}

// backticks returns the length of the longest run of backticks in s.
func backticks(s string) int {
	longest, current := 0, 0
	for i := range len(s) {
		if s[i] != '`' {
			current = 0
			continue
		}
		current++
		longest = max(longest, current)
	}
	return longest
}
