// Package markdown renders sanitized GitHub-flavored markdown and resolves
// wiki links ([[Doc title]]) and item keys (BOARD-42) to app URLs.
package markdown

import (
	"bytes"
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// resolverCtxKey is a unique goldmark parser context key.
var resolverCtxKey = parser.NewContextKey()

// Resolver resolves wiki titles and item keys to URLs for the current render.
type Resolver struct {
	Wiki func(title string) (url string, ok bool)
	Item func(key string) (url string, ok bool)
}

// Renderer renders and sanitizes markdown.
type Renderer struct {
	md   goldmark.Markdown
	pol  *bluemonday.Policy
	snip *bluemonday.Policy
}

// New builds a Renderer.
func New() *Renderer {
	ext := &resolverExtension{}
	md := goldmark.New(
		goldmark.WithExtensions(extension.GFM, ext),
	)
	p := bluemonday.UGCPolicy()
	p.AllowRelativeURLs(true)
	p.AllowElements("mark", "details", "summary", "del", "ins", "kbd", "samp", "figure", "figcaption")
	p.AllowAttrs("type", "checked", "disabled").OnElements("input")
	p.AllowAttrs("class").OnElements("input", "li", "ul", "ol", "code", "pre", "table", "th", "td")
	p.AllowAttrs("align").OnElements("th", "td")
	p.AllowAttrs("id").Matching(regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)).OnElements("h1", "h2", "h3", "h4", "h5", "h6")
	p.AllowAttrs("src", "alt", "title").OnElements("img")
	snip := bluemonday.NewPolicy()
	snip.AllowElements("mark")

	return &Renderer{md: md, pol: p, snip: snip}
}

// Render converts markdown to sanitized HTML.
func (r *Renderer) Render(ctx context.Context, src string, res Resolver) (string, error) {
	if strings.TrimSpace(src) == "" {
		return "", nil
	}
	pc := parser.NewContext()
	pc.Set(resolverCtxKey, res)
	src = linkifyItemKeys(src, res.Item)
	var buf bytes.Buffer
	if err := r.md.Convert([]byte(src), &buf, parser.WithContext(pc)); err != nil {
		return "", err
	}
	return r.pol.Sanitize(buf.String()), nil
}

// SanitizeSnippet permits only <mark> tags in FTS snippets.
func (r *Renderer) SanitizeSnippet(s string) string { return r.snip.Sanitize(s) }

var checklistRE = regexp.MustCompile(`(?m)^\s*[-*+]\s+\[( |x|X)\]\s`)

// ChecklistCounts returns how many markdown checkboxes are done and total.
func ChecklistCounts(body string) (done, total int) {
	matches := checklistRE.FindAllStringSubmatch(withoutFences(body), -1)
	for _, m := range matches {
		total++
		if strings.EqualFold(m[1], "x") {
			done++
		}
	}
	return done, total
}

var (
	wikiRE  = regexp.MustCompile(`\[\[([^\]\n]+)\]\]`)
	itemRE  = regexp.MustCompile(`\b[A-Z][A-Z0-9]{0,9}-[0-9]+\b`)
	fenceRE = regexp.MustCompile("(?m)^\\s*```")
)

// ExtractedLink is a raw reference found in markdown.
type ExtractedLink struct {
	Kind  string // "doc" or "item"
	Value string
}

// ExtractLinks returns raw wiki and item references from markdown, ignoring
// fenced code blocks.
func ExtractLinks(body string) []ExtractedLink {
	clean := withoutFences(body)
	var out []ExtractedLink
	for _, m := range wikiRE.FindAllStringSubmatch(clean, -1) {
		if t := strings.TrimSpace(m[1]); t != "" {
			out = append(out, ExtractedLink{Kind: "doc", Value: t})
		}
	}
	for _, key := range itemRE.FindAllString(clean, -1) {
		out = append(out, ExtractedLink{Kind: "item", Value: key})
	}
	return out
}

// withoutFences blanks out fenced code blocks so link detection does not
// produce false positives.
func withoutFences(src string) string {
	lines := strings.Split(src, "\n")
	inFence := false
	for i, line := range lines {
		if fenceRE.MatchString(line) {
			inFence = !inFence
			lines[i] = ""
			continue
		}
		if inFence {
			lines[i] = ""
		}
	}
	return strings.Join(lines, "\n")
}

// --- goldmark inline parsers ---------------------------------------------

type resolverExtension struct{}

func (e *resolverExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(parser.WithInlineParsers(
		util.Prioritized(&wikiParser{}, 100),
	))
}

type wikiParser struct{}

func (p *wikiParser) Trigger() []byte { return []byte{'['} }

func (p *wikiParser) Parse(parent ast.Node, reader text.Reader, pc parser.Context) ast.Node {
	line, _ := reader.PeekLine()
	if len(line) < 4 || line[0] != '[' || line[1] != '[' {
		return nil
	}
	end := bytes.Index(line[2:], []byte("]]"))
	if end < 0 {
		return nil
	}
	raw := strings.TrimSpace(string(line[2 : 2+end]))
	if raw == "" || strings.ContainsAny(raw, "\n\r") {
		return nil
	}
	consumed := 2 + end + 2
	res := pc.Get(resolverCtxKey)
	r, _ := res.(Resolver)
	url := ""
	if r.Wiki != nil {
		url, _ = r.Wiki(raw)
	}
	reader.Advance(consumed)
	if url == "" {
		// Unresolved link: render as literal text.
		s := ast.NewString([]byte("[[" + raw + "]]"))
		s.SetRaw(true)
		return s
	}
	link := ast.NewLink()
	link.Destination = []byte(url)
	link.AppendChild(link, ast.NewString([]byte(raw)))
	return link
}

// linkifyItemKeys rewrites KEY-42 references into markdown links. Goldmark
// inline parsers only run at punctuation/space positions, so letter-prefixed
// keys are handled here instead. Fenced code blocks, indented code and inline
// code spans are left untouched.
func linkifyItemKeys(src string, resolve func(string) (string, bool)) string {
	if resolve == nil {
		return src
	}
	lines := strings.Split(src, "\n")
	inFence := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t") {
			continue
		}
		parts := strings.Split(line, "`")
		for j := 0; j < len(parts); j += 2 {
			parts[j] = itemRE.ReplaceAllStringFunc(parts[j], func(key string) string {
				if u, ok := resolve(key); ok && u != "" {
					return "[" + key + "](" + u + ")"
				}
				return key
			})
		}
		lines[i] = strings.Join(parts, "`")
	}
	return strings.Join(lines, "\n")
}

// ErrNoRenderer is retained for callers that need a sentinel.
var ErrNoRenderer = errors.New("markdown renderer unavailable")
