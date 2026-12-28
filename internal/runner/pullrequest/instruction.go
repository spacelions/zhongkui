// instruction.go assembles the prompt for an automated pull request review:
// keeps the trusted workflow sheet below its first divider, expands pinned
// includes in place, substitutes the pull request number, round and reviewer
// placeholders, checks for unresolved placeholders, and appends the service
// run directions.

package pullrequest

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"unicode"

	"github.com/spacelions/zhongkui/internal/assemble/issue"
	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/check/form"
)

// Trusted pinned sheet paths on main.
const (
	TrustedSheetRoot    = "docs/workflow"
	SheetReview         = "docs/workflow/5a-review-a-pull-request.md"
	SheetSecurityReview = "docs/workflow/5b-review-the-security.md"
)

//go:embed instruction.tmpl
var instructionTemplateText string

var (
	instructionTmpl = template.Must(
		template.New("instruction.tmpl").Parse(instructionTemplateText),
	)
	includeLinePattern = regexp.MustCompile(
		`^\[Include:\s*[^\]]+\]\(([^)]+)\)$`,
	)
	unresolvedPlaceholderPattern = regexp.MustCompile(`\{[A-Z][A-Z0-9_]*\}`)
)

// InstructionInput supplies the pinned main texts and run parameters for pure
// review instruction expansion.
type InstructionInput struct {
	Role, Repository, Reviewer string
	HeadSHA, MainSHA           string
	IssueIdentifier            string
	Path                       assemblepullrequest.Scope
	Number, Round, FormVersion int
	Criteria                   issue.CriteriaResult
	OpenFindings               []form.EarlierRef
	ManualRounds               []int
	Unverified                 []string
	CheckoutDir, MaterialDir   string
	ScratchDir, ResultFile     string
	HasAgentsFile              bool
	Files                      map[string]string
}

type instructionView struct {
	InstructionInput
	FormName     string
	IsReview     bool
	IsProtDocs   bool
	Heading      string
	HasIssueFile bool
}

// ExpandInstruction expands the pinned workflow sheet and relative includes
// from in.Files, substitutes the pull request number, round and reviewer
// placeholders, checks for unresolved placeholders, and appends the versioned
// service instruction. When any required pinned path is absent from in.Files,
// it returns the sorted list of missing paths so the caller can fetch them
// from the pinned main commit.
func ExpandInstruction(
	in InstructionInput,
) (rendered string, missing []string, err error) {
	sheet, err := validateInstructionInput(in)
	if err != nil {
		return "", nil, err
	}
	raw, ok := in.Files[sheet]
	if !ok {
		return "", []string{sheet}, nil
	}
	body, err := belowFirstDelimiter(raw, sheet)
	if err != nil {
		return "", nil, err
	}
	missSet := map[string]struct{}{}
	expanded, err := expandIncludes(
		sheet, body, in.Files, []string{sheet}, missSet,
	)
	if err != nil {
		return "", nil, err
	}
	if len(missSet) > 0 {
		out := make([]string, 0, len(missSet))
		for p := range missSet {
			out = append(out, p)
		}
		slices.Sort(out)
		return "", out, nil
	}
	filled := strings.NewReplacer(
		"{PR}", strconv.Itoa(in.Number),
		"{ROUND}", strconv.Itoa(in.Round),
		"{REVIEWER}", in.Reviewer,
	).Replace(expanded)
	if found := unresolvedPlaceholderPattern.FindString(filled); found != "" {
		return "", nil, fmt.Errorf("unresolved placeholder %s in %s",
			found, sheet)
	}
	suffix, err := renderServiceAppendix(in)
	return strings.TrimRight(filled, "\n") + "\n\n---\n\n" +
		strings.TrimLeft(suffix, "\n"), nil, err
}

func sheetPath(role string) (string, error) {
	switch role {
	case assemblepullrequest.StepReview:
		return SheetReview, nil
	case assemblepullrequest.StepSecurityReview:
		return SheetSecurityReview, nil
	default:
		return "", fmt.Errorf("unsupported review role %q", role)
	}
}

func validateInstructionInput(in InstructionInput) (string, error) {
	sheet, err := sheetPath(in.Role)
	if err != nil {
		return "", err
	}
	if in.FormVersion != form.Version {
		return "", fmt.Errorf("unsupported form version %d", in.FormVersion)
	}
	if strings.TrimSpace(in.Repository) == "" || in.Number < 1 ||
		in.Round < 1 || !singleLineNonEmpty(in.Reviewer) {
		return "", errors.New("instruction requires repository, " +
			"pull request number, round and reviewer")
	}
	if in.HeadSHA == "" || in.MainSHA == "" {
		return "", errors.New("instruction requires pinned head and main SHAs")
	}
	for name, p := range map[string]string{
		"checkout": in.CheckoutDir, "material": in.MaterialDir,
		"scratch": in.ScratchDir, "result": in.ResultFile,
	} {
		if strings.TrimSpace(p) == "" {
			return "", fmt.Errorf("instruction missing %s path", name)
		}
	}
	return sheet, nil
}

func belowFirstDelimiter(raw, sheet string) (string, error) {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	idx := slices.IndexFunc(lines, func(line string) bool {
		return strings.TrimSpace(line) == "---"
	})
	if idx < 0 {
		return "", fmt.Errorf("sheet %s has no --- delimiter", sheet)
	}
	rest := lines[idx+1:]
	for len(rest) > 0 && strings.TrimSpace(rest[0]) == "" {
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return "", fmt.Errorf("sheet %s has no content below ---", sheet)
	}
	return strings.Join(rest, "\n"), nil
}

func expandIncludes(
	curPath, text string, files map[string]string,
	stack []string, missing map[string]struct{},
) (string, error) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "[Include:") {
			out = append(out, line)
			continue
		}
		m := includeLinePattern.FindStringSubmatch(trimmed)
		if m == nil {
			return "", fmt.Errorf(
				"malformed include directive in %s: %q", curPath, trimmed,
			)
		}
		target, err := resolveIncludePath(curPath, m[1])
		if err != nil {
			return "", err
		}
		if slices.Contains(stack, target) {
			return "", fmt.Errorf("include cycle detected at %s", target)
		}
		incText, ok := files[target]
		if !ok {
			missing[target] = struct{}{}
			continue
		}
		nested, err := expandIncludes(
			target, incText, files, append(stack, target), missing,
		)
		if err != nil {
			return "", err
		}
		out = append(out, strings.TrimRight(nested, "\n"))
	}
	return strings.Join(out, "\n"), nil
}

func resolveIncludePath(curPath, target string) (string, error) {
	t := strings.TrimSpace(target)
	if t == "" || strings.HasPrefix(t, "/") ||
		strings.ContainsAny(t, "\\?#\x00\r\n") {
		return "", fmt.Errorf(
			"include path %q in %s is outside %s", t, curPath, TrustedSheetRoot,
		)
	}
	resolved := path.Clean(path.Join(path.Dir(curPath), t))
	if !strings.HasPrefix(resolved, TrustedSheetRoot+"/") {
		return "", fmt.Errorf(
			"include path %q in %s escapes %s", t, curPath, TrustedSheetRoot,
		)
	}
	return resolved, nil
}

func renderServiceAppendix(in InstructionInput) (string, error) {
	formName := form.Review
	heading := fmt.Sprintf("**Round %d review (%s)**", in.Round, in.Reviewer)
	if in.Role == assemblepullrequest.StepSecurityReview {
		formName = form.SecurityReview
		heading = fmt.Sprintf(
			"**Round %d security review (%s)**", in.Round, in.Reviewer,
		)
	}
	in.ManualRounds = filterManualRounds(in.ManualRounds, in.Round)
	view := instructionView{
		InstructionInput: in,
		FormName:         formName,
		IsReview:         in.Role == assemblepullrequest.StepReview,
		IsProtDocs:       in.Path == assemblepullrequest.ScopeProtectedDocs,
		Heading:          heading,
		HasIssueFile:     in.Criteria.HasIssue,
	}
	var buf bytes.Buffer
	err := instructionTmpl.Execute(&buf, view)
	return buf.String(), err
}

func singleLineNonEmpty(s string) bool {
	return strings.TrimSpace(s) != "" &&
		!strings.ContainsFunc(s, func(r rune) bool {
			return r == '\n' || r == '\r' || unicode.Is(unicode.Cc, r)
		})
}

const maxIncludeHops = 32

func expandWithFetcher(
	in InstructionInput, fetch func(string) ([]byte, error),
) (string, error) {
	if in.Files == nil {
		in.Files = map[string]string{}
	}
	for range maxIncludeHops {
		text, missing, err := ExpandInstruction(in)
		if err != nil || len(missing) == 0 {
			return text, err
		}
		for _, p := range missing {
			data, err := fetch(p)
			if err != nil {
				return "", err
			}
			in.Files[p] = string(data)
		}
	}
	return "", errors.New("workflow include expansion exceeded depth limit")
}
