package documents

import (
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"

	"github.com/aiviarium/rookery/rookery/platform/entities"
)

// markdown reads what documents say: CommonMark with GitHub's tables, task
// lists and strikethrough, which the guide names for blocks.
var markdown = goldmark.New(goldmark.WithExtensions(extension.Table, extension.TaskList, extension.Strikethrough))

// maxMentions is the most references a document gives the entity index.
const maxMentions = 1000

// htmlTag is a tag of an HTML block, such as a toggle's <summary>, which
// has its text kept and its markup dropped.
var htmlTag = regexp.MustCompile(`<[^>]*>`)

// Extract is what a Markdown text puts in the indexes: its plain text,
// the first line of its first block with text as the title, and the
// entities its links name, in order.
func Extract(md string) Index {
	src := []byte(md)
	root := markdown.Parser().Parse(text.NewReader(src))
	var ix Index
	var blocks []string
	seen := map[string]bool{}
	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Link:
			ix.Mentions = mention(ix.Mentions, seen, string(n.Destination))
		case *ast.AutoLink:
			ix.Mentions = mention(ix.Mentions, seen, string(n.URL(src)))
		}
		return ast.WalkContinue, nil
	})
	for n := root.FirstChild(); n != nil; n = n.NextSibling() {
		blockText(n, src, &blocks)
	}
	ix.Text = strings.Join(blocks, "\n")
	for _, b := range blocks {
		if line, _, _ := strings.Cut(b, "\n"); strings.TrimSpace(line) != "" {
			ix.Title = strings.TrimSpace(line)
			break
		}
	}
	return ix
}

// mention adds uri to the mentions when it names an entity: a link to
// another scheme than the web's.
func mention(list []string, seen map[string]bool, uri string) []string {
	scheme, _, err := entities.ParseURI(uri)
	if err != nil || seen[uri] || len(list) >= maxMentions {
		return list
	}
	switch scheme {
	case "http", "https", "ftp", "ftps", "file", "ws", "wss":
		return list
	}
	seen[uri] = true
	return append(list, uri)
}

// blockText adds the text of each block under n, one string per block with
// its lines apart.
func blockText(n ast.Node, src []byte, out *[]string) {
	switch n := n.(type) {
	case *ast.FencedCodeBlock, *ast.CodeBlock:
		lines := n.Lines()
		var b strings.Builder
		for i := 0; i < lines.Len(); i++ {
			s := lines.At(i)
			b.Write(s.Value(src))
		}
		add(out, strings.TrimRight(b.String(), "\n"))
	case *ast.HTMLBlock:
		lines := n.Lines()
		var b strings.Builder
		for i := 0; i < lines.Len(); i++ {
			s := lines.At(i)
			b.WriteString(htmlTag.ReplaceAllString(string(s.Value(src)), ""))
		}
		add(out, strings.TrimSpace(b.String()))
	case *ast.Paragraph, *ast.TextBlock, *ast.Heading, *extast.TableCell:
		var b strings.Builder
		inlineText(n, src, &b)
		add(out, strings.TrimSpace(b.String()))
	default:
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			blockText(c, src, out)
		}
	}
}

func add(out *[]string, s string) {
	if s != "" {
		*out = append(*out, s)
	}
}

// inlineText writes the text of the inlines under n: no markup, a link's
// label rather than its address, and a break as a new line.
func inlineText(n ast.Node, src []byte, b *strings.Builder) {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch c := c.(type) {
		case *ast.Text:
			b.Write(c.Segment.Value(src))
			if c.SoftLineBreak() || c.HardLineBreak() {
				b.WriteByte('\n')
			}
		case *ast.String:
			b.Write(c.Value)
		case *ast.AutoLink:
			b.Write(c.Label(src))
		case *ast.RawHTML, *extast.TaskCheckBox:
		default:
			inlineText(c, src, b)
		}
	}
}
