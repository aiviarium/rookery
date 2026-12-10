package documents

import (
	"mime"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// previewChars is how many characters of the search text a derived preview
// holds.
const previewChars = 500

// mediaTypeOf is the type of a media type, without its parameters, such as
// text/markdown; ok is false for one that is not type/subtype.
func mediaTypeOf(mediaType string) (string, bool) {
	t, _, err := mime.ParseMediaType(mediaType)
	return t, err == nil && strings.Contains(t, "/") && len(mediaType) <= 255
}

// isText reports whether a media type is a text type: its content is UTF-8
// text.
func isText(mediaType string) bool {
	t, _ := mediaTypeOf(mediaType)
	return strings.HasPrefix(t, "text/")
}

// derive is what text content of a media type gives: the entities it
// mentions and its plain text, with the markup stripped, whose first line is
// its title. Only Markdown mentions anything.
func derive(mediaType, text string) Index {
	switch t, _ := mediaTypeOf(mediaType); t {
	case "text/markdown":
		return Extract(text)
	case "text/html":
		text = htmlText(text)
	}
	return Index{Title: firstLine(text), Text: text}
}

func firstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// blockTags are the HTML elements that start a new line of text.
var blockTags = map[string]bool{"address": true, "article": true, "aside": true, "blockquote": true, "br": true,
	"dd": true, "div": true, "dl": true, "dt": true, "figcaption": true, "footer": true, "form": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "header": true, "hr": true,
	"li": true, "main": true, "nav": true, "ol": true, "p": true, "pre": true, "section": true,
	"table": true, "td": true, "th": true, "title": true, "tr": true, "ul": true}

// htmlText is the text of an HTML document: no tags, no scripts or styles,
// entities decoded, a line for each block and its spaces folded.
func htmlText(s string) string {
	z := html.NewTokenizer(strings.NewReader(s))
	var b strings.Builder
	skip := "" // the script or style whose end tag is awaited
	for {
		switch tt := z.Next(); tt {
		case html.ErrorToken:
			return foldSpaces(b.String())
		case html.TextToken:
			if skip == "" {
				b.Write(z.Text())
			}
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			tag := string(name)
			switch {
			case skip != "":
				if tt == html.EndTagToken && tag == skip {
					skip = ""
				}
			case tag == "script" || tag == "style":
				if tt == html.StartTagToken {
					skip = tag
				}
			case blockTags[tag]:
				b.WriteByte('\n')
			}
		}
	}
}

// foldSpaces folds each line's white space to single spaces and drops the
// lines left empty.
func foldSpaces(s string) string {
	var lines []string
	for _, line := range strings.Split(s, "\n") {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// previewOf is the first previewChars characters of a text, cut at a word.
func previewOf(text string) string {
	n := 0
	for i, r := range text {
		if n == previewChars {
			head := text[:i]
			// A cut inside a word goes back to the word before it.
			if last, _ := utf8.DecodeLastRuneInString(head); !unicode.IsSpace(r) && !unicode.IsSpace(last) {
				if j := strings.LastIndexFunc(head, unicode.IsSpace); j >= 0 {
					head = head[:j]
				}
			}
			return strings.TrimSpace(head)
		}
		n++
	}
	return strings.TrimSpace(text)
}
