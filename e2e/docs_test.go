package e2e_test

import (
	"io/fs"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// linkTarget finds what a Markdown link points at: [text](target), the
// include lines on the sheets among them, and [name]: target. A target in
// <> may hold spaces.
var linkTarget = regexp.MustCompile(
	`(?m)(?:\]\(\s*|^ {0,3}\[[^\]^][^\]]*\]:\s+)(<[^>\n]*>|[^)\s]+)`,
)

// SPA-232 AC4: every relative link in the documents points to a file. The
// test is about the whole repository, so it sits with the end-to-end tests.
func TestDocumentLinks(t *testing.T) {
	for _, link := range deadLinks(t, os.DirFS("..")) {
		t.Errorf("dead link: %s", link)
	}
}

// The documents have no dead link to find, so this shows that one would be.
func TestDeadLinksAreFound(t *testing.T) {
	file := func(text string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte(text)}
	}
	docs := fstest.MapFS{
		"README.md": file("[a](AGENTS.md) [b](<docs/a b.md> \"B\")\n" +
			"[c](https://example.com/x.md) [d](#here) [e](docs#here)\n" +
			"[f](gone.md#here)\n"),
		"AGENTS.md": file("[g]: /docs/a%20b.md\n[h]: <gone too.md>\n"),
		"docs/a b.md": file("[Include: i](deep/i.md)\n" +
			"[Include: j](deep/j.md)\n[k](../../outside.md)\n"),
		"docs/deep/i.md": file("![l](../../README.md) ![m](m.png)\n" +
			"[n](/AGENTS.md) [o](/docs/) [p](%zz)\n"),
		"other.md": file("[q](not-a-document.md)\n"),
	}
	want := []string{
		"README.md: gone.md#here",
		"AGENTS.md: gone too.md",
		"docs/a b.md: deep/j.md",
		"docs/a b.md: ../../outside.md",
		"docs/deep/i.md: m.png",
		"docs/deep/i.md: %zz",
	}
	if got := deadLinks(t, docs); !slices.Equal(got, want) {
		t.Errorf("dead links:\ngot  %q\nwant %q", got, want)
	}
}

// deadLinks lists, as "document: target", each relative link in README.md,
// AGENTS.md and the Markdown files under docs/ whose file does not exist.
func deadLinks(t *testing.T, repo fs.FS) []string {
	t.Helper()
	var dead []string
	eachDocument(t, repo, func(doc, text string) {
		for _, match := range linkTarget.FindAllStringSubmatch(text, -1) {
			target := strings.Trim(match[1], "<>")
			if !linkExists(repo, doc, target) {
				dead = append(dead, doc+": "+target)
			}
		}
	})
	return dead
}

// eachDocument calls check with each of README.md, AGENTS.md and the Markdown
// files under docs/.
func eachDocument(t *testing.T, repo fs.FS, check func(doc, text string)) {
	t.Helper()
	docs := []string{"README.md", "AGENTS.md"}
	err := fs.WalkDir(repo, "docs",
		func(name string, entry fs.DirEntry, err error) error {
			if err == nil && !entry.IsDir() && path.Ext(name) == ".md" {
				docs = append(docs, name)
			}
			return err
		})
	if err != nil {
		t.Fatal(err)
	}
	for _, doc := range docs {
		text, err := fs.ReadFile(repo, doc)
		if err != nil {
			t.Fatal(err)
		}
		check(doc, string(text))
	}
}

// codeQuote finds a text in code quotes.
var codeQuote = regexp.MustCompile("`([^`\n]+)`")

// SPA-285 AC4: a path in code quotes that starts with one of the repository's
// top-level folders names a file or folder that exists, and one with * in it
// matches at least one.
func TestDocumentPaths(t *testing.T) {
	for _, missing := range missingPaths(t, os.DirFS("..")) {
		t.Errorf("no such path: %s", missing)
	}
}

// The documents name no missing path, so this shows that one would be found.
func TestMissingPathsAreFound(t *testing.T) {
	file := func(text string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte(text)}
	}
	docs := fstest.MapFS{
		"README.md": file("`docs/a.md` `docs/` `docs/*.md` `docs/**`\n" +
			"`docs/gone.md` and `e2e/*.txtar`, `.hidden/gone`\n"),
		"AGENTS.md": file("`os/exec` `gone.md` `bin/zk` `go test ./docs/x`\n" +
			"docs/unquoted.md `e2e/gone/` `./...` `./bin/zk`\n"),
		"docs/a.md":    file("```sh\ndocs/fenced.md\n```\n`e2e/b.go`\n"),
		"e2e/b.go":     file(""),
		".hidden/here": file(""),
	}
	want := []string{
		"README.md: docs/gone.md",
		"README.md: e2e/*.txtar",
		"README.md: .hidden/gone",
		"AGENTS.md: e2e/gone/",
	}
	if got := missingPaths(t, docs); !slices.Equal(got, want) {
		t.Errorf("missing paths:\ngot  %q\nwant %q", got, want)
	}
}

// missingPaths lists, as "document: path", each path in code quotes in the
// documents that starts with a top-level folder and matches nothing.
func missingPaths(t *testing.T, repo fs.FS) []string {
	t.Helper()
	var missing []string
	eachDocument(t, repo, func(doc, text string) {
		for _, match := range codeQuote.FindAllStringSubmatch(text, -1) {
			quoted := match[1]
			top, _, found := strings.Cut(quoted, "/")
			if !found || top == "." {
				continue
			}
			if info, err := fs.Stat(repo, top); err != nil || !info.IsDir() {
				continue
			}
			names, err := fs.Glob(repo, path.Clean(quoted))
			if err != nil || len(names) == 0 {
				missing = append(missing, doc+": "+quoted)
			}
		}
	})
	return missing
}

// linkExists reports whether a link in doc leads somewhere. A web address is
// not checked, nor a heading: a link to one alone leads to doc's own folder.
// A target that starts with / is read from the top of the repository, as
// GitHub does.
func linkExists(repo fs.FS, doc, target string) bool {
	link, err := url.Parse(target)
	if err != nil {
		return false
	}
	if link.Scheme != "" {
		return true
	}
	file, fromTop := strings.CutPrefix(link.Path, "/")
	if !fromTop {
		file = path.Join(path.Dir(doc), file)
	}
	_, err = fs.Stat(repo, path.Clean(file))
	return err == nil
}
