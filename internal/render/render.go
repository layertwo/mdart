// Package render turns markdown source into safe HTML for the reader page.
//
// Goldmark's default HTML renderer escapes raw HTML embedded in the markdown
// and drops dangerous URL schemes (javascript:, vbscript:, non-image data:),
// so published documents cannot inject scripts; only genuine markdown syntax
// becomes HTML. GitHub-Flavored Markdown extensions (tables, strikethrough,
// autolinks, task lists) and automatic heading IDs are enabled.
package render

import (
	"bytes"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
)

var md = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithParserOptions(parser.WithAutoHeadingID()),
)

// ToHTML renders markdown source to an HTML fragment (the reader page wraps it).
func ToHTML(src string) (string, error) {
	var buf bytes.Buffer
	if err := md.Convert([]byte(src), &buf); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// ExtractTitle returns the text of a leading "# Heading" line if the markdown
// starts with one (ignoring leading blank lines), or "" otherwise.
func ExtractTitle(src string) string {
	title, _ := leadingH1(src)
	return title
}

// StripMatchingLeadingH1 removes a leading "# Heading" line when its text
// matches title (case-insensitively), preventing a duplicate H1 below the
// reader's document title header while leaving raw markdown untouched.
func StripMatchingLeadingH1(src, title string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		return src
	}
	h1, rest := leadingH1(src)
	if h1 != "" && strings.EqualFold(h1, title) {
		return rest
	}
	return src
}

func leadingH1(src string) (heading, rest string) {
	s := strings.TrimPrefix(src, "\ufeff")
	pos := 0
	for pos < len(s) {
		nl := strings.IndexByte(s[pos:], '\n')
		var line string
		var next int
		if nl < 0 {
			line = s[pos:]
			next = len(s)
		} else {
			line = s[pos : pos+nl]
			next = pos + nl + 1
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			pos = next
			continue
		}
		if strings.HasPrefix(trimmed, "# ") || strings.HasPrefix(trimmed, "#\t") {
			h := strings.TrimSpace(trimmed[2:])
			h = strings.TrimSpace(strings.TrimRight(h, "#"))
			return h, strings.TrimLeft(s[next:], "\r\n")
		}
		return "", src
	}
	return "", src
}
