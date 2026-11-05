package report

import (
	"regexp"
	"strings"
	"testing"
)

// bitwiseTruncRE matches the "| 0" truncation idiom while ignoring the "|| 0" default
var bitwiseTruncRE = regexp.MustCompile(`[^|]\|\s*0`)

// TestReportJSNoNumberFormatting keeps numeric formatting in the Go model.
// It rejects formatting calls in executable report.js code, excluding comments.
func TestReportJSNoNumberFormatting(t *testing.T) {
	raw, err := assetsFS.ReadFile("assets/report.js")
	if err != nil {
		t.Fatalf("read report.js: %v", err)
	}
	code := stripJSComments(string(raw))

	banned := []string{
		"toFixed",
		"toLocaleString",
		"Intl.NumberFormat",
		"toPrecision",
		"toExponential",
		"Number(",
	}
	for _, b := range banned {
		if strings.Contains(code, b) {
			t.Errorf("report.js executable code contains a number-formatting call %q; "+
				"the client must use the model's preformatted Core/Suffix/Modes text", b)
		}
	}

	// Rounding is the other way a number could be reshaped on its way to the DOM, and the
	// client has exactly two sanctioned uses of it: roundHalfUp, which the chart tooltip's
	// percent goes through and which mirrors report.go's rounding expression (pinned value
	// for value by TestClientPctTextMatchesGo), and truncInt, which produces array indices
	// and facet column counts. Banning rounding outright is a lint the code can route
	// around, so the lint names each exception and checks its location instead. Every idiom
	// is listed, "% 1" and "| 0" included: a ban that stops at the named calls just moves
	// the truncation to an operator.
	rest, half, ok := splitOutFunction(code, "roundHalfUp")
	if !ok {
		t.Fatal("report.js has no roundHalfUp function: the rounding exception this lint scopes " +
			"to it is gone, and so is the reason to allow a rounding call anywhere")
	}
	rest, trunc, ok := splitOutFunction(rest, "truncInt")
	if !ok {
		t.Fatal("report.js has no truncInt function: the truncation exception this lint scopes " +
			"to it is gone, and so is the reason to allow a truncation anywhere")
	}
	rounding := []string{"Math.round", "Math.trunc", "Math.ceil", "Math.floor", "% 1"}
	for _, b := range rounding {
		if strings.Contains(rest, b) {
			t.Errorf("report.js rounds a number (%q) outside roundHalfUp/truncInt; how a number reads "+
				"is a decision that belongs in Go, and the client exceptions are pinned by name", b)
		}
	}
	// "| 0" is a truncation the Math.* list does not name, so it is banned by its own rule.
	// "|| 0" is a default, not a truncation
	if loc := bitwiseTruncRE.FindString(rest); loc != "" {
		t.Errorf("report.js truncates with %q outside truncInt; the operator form is a truncation "+
			"like any other, and a lint that misses it bans nothing", strings.TrimSpace(loc))
	}
	if !strings.Contains(half, "Math.floor(v + 0.5)") {
		t.Errorf("roundHalfUp does not round the way report.go's roundHalfUp does "+
			"(math.Floor(v + 0.5)); its body is %q", half)
	}
	if !strings.Contains(trunc, "v | 0") {
		t.Errorf("truncInt no longer truncates, so the scoped exception no longer describes it: %q", trunc)
	}

	// parseFloat is only forbidden when it is fed a model value and then re-emitted;
	// report.js does not use parseFloat at all, so the simplest honest lint is to
	// forbid parseFloat outright (it has no legitimate use in a display-only client)
	if strings.Contains(code, "parseFloat") || strings.Contains(code, "parseInt") {
		t.Errorf("report.js uses parseFloat/parseInt; a display-only client keys on the raw " +
			"model Value and echoes text - it never parses a number out of model text")
	}
}

// TestStripJSCommentsIsLiteralAware guards the hardened stripper: a "//" or "/*" inside a JS string
// must not truncate the code that follows (hiding a banned token), and genuine comments must still be removed
func TestStripJSCommentsIsLiteralAware(t *testing.T) {
	// A banned token after a "//" that lives inside a string literal must survive
	if got := stripJSComments(`var u = "https://x"; v.toFixed(2);`); !strings.Contains(got, "toFixed") {
		t.Errorf("literal-aware stripper dropped code after an in-string // : %q", got)
	}
	// Same for a template literal and single quotes
	if got := stripJSComments("var u = `a//b`; v.toFixed(2);"); !strings.Contains(got, "toFixed") {
		t.Errorf("stripper mishandled a template literal containing // : %q", got)
	}
	if got := stripJSComments(`var u = 'p/*q'; v.toFixed(2);`); !strings.Contains(got, "toFixed") {
		t.Errorf("stripper treated /* inside a string as a block comment: %q", got)
	}
	// A genuine line comment is removed (so documentation that names a banned call
	// does not trip the lint)
	if got := stripJSComments("var a = 1; // toFixed is banned\n"); strings.Contains(got, "toFixed") {
		t.Errorf("stripper failed to remove a real line comment: %q", got)
	}
	// A genuine block comment is removed
	if got := stripJSComments("var a = 1; /* toFixed */ var b = 2;"); strings.Contains(got, "toFixed") {
		t.Errorf("stripper failed to remove a real block comment: %q", got)
	}
	// An escaped quote inside a string does not end the string early
	if got := stripJSComments(`var u = "a\"//b"; v.toFixed(2);`); !strings.Contains(got, "toFixed") {
		t.Errorf("stripper ended a string at an escaped quote: %q", got)
	}
}

// splitOutFunction cuts one named function declaration out of comment-stripped JS: it returns
// the source without it and the body it removed, so a lint can hold one function to a different
// rule than the rest of the file. The body ends at the brace that closes the declaration,
// counted over the source (comments are already gone; a brace inside a string literal in this
// file would break the count, and there is none).
func splitOutFunction(code, name string) (rest, body string, ok bool) {
	start := strings.Index(code, "function "+name+"(")
	if start < 0 {
		return code, "", false
	}
	open := strings.Index(code[start:], "{")
	if open < 0 {
		return code, "", false
	}
	depth := 0
	for i := start + open; i < len(code); i++ {
		switch code[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return code[:start] + code[i+1:], code[start : i+1], true
			}
		}
	}
	return code, "", false
}

// stripJSComments removes // line and /* ... */ block comments so the denylist checks executable
// code, not the documentation that names the banned calls. It is string-literal-aware: a "//" or
// "/*" inside a JS string ('...', "...", or a template literal) is not treated as a comment, so it
// never masks a banned token sitting in real code after an in-string "//"
func stripJSComments(src string) string {
	var b strings.Builder
	const (
		normal = iota
		inLine // //...
		inBlock
		inStr // ' or " or ` (quote in `quote`)
	)
	state := normal
	var quote byte
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch state {
		case normal:
			switch {
			case c == '/' && i+1 < len(src) && src[i+1] == '/':
				state = inLine
				i++ // consume the second '/'
			case c == '/' && i+1 < len(src) && src[i+1] == '*':
				state = inBlock
				i++ // consume the '*'
			case c == '"' || c == '\'' || c == '`':
				state, quote = inStr, c
				b.WriteByte(c)
			default:
				b.WriteByte(c)
			}
		case inLine:
			if c == '\n' {
				state = normal
				b.WriteByte(c) // keep the newline so line structure survives
			}
			// else: swallow the comment character
		case inBlock:
			if c == '*' && i+1 < len(src) && src[i+1] == '/' {
				state = normal
				i++ // consume the '/'
			}
			// else: swallow the comment character
		case inStr:
			b.WriteByte(c)
			if c == '\\' && i+1 < len(src) {
				b.WriteByte(src[i+1]) // preserve an escaped char (e.g. \" \\) intact
				i++
				continue
			}
			if c == quote {
				state = normal
			}
		}
	}
	return b.String()
}
