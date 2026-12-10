// Package fts translates the websearch-shaped text the platform takes for search
// into an FTS5 MATCH query (storage.collections.reads.search).
package fts

import (
	"strings"
	"unicode"
)

// Translate turns text into an FTS5 query: a quoted phrase stays a phrase,
// bare words are quoted terms ANDed, "or" becomes OR and a leading - is
// NOT. An empty result matches nothing.
func Translate(s string) string {
	var terms []string
	i := 0
	for i < len(s) {
		for i < len(s) && s[i] == ' ' {
			i++
		}
		if i >= len(s) {
			break
		}
		not := false
		if s[i] == '-' {
			not = true
			i++
		}
		var term string
		if i < len(s) && s[i] == '"' {
			i++
			start := i
			for i < len(s) && s[i] != '"' {
				i++
			}
			term = s[start:i]
			if i < len(s) {
				i++
			}
		} else {
			start := i
			for i < len(s) && s[i] != ' ' {
				i++
			}
			term = s[start:i]
		}
		if term == "" || strings.IndexFunc(term, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) < 0 {
			continue
		}
		up := strings.ToUpper(term)
		if !not && (up == "OR" || up == "AND" || up == "NOT") {
			if up == "OR" && len(terms) > 0 {
				terms = append(terms, "OR")
			}
			continue
		}
		q := `"` + strings.ReplaceAll(term, `"`, `""`) + `"`
		if not {
			// FTS5's NOT is a binary operator: it follows the term it
			// excludes from, with no AND between them.
			if len(terms) > 0 {
				last := terms[len(terms)-1]
				if last == "OR" || last == "AND" {
					terms = terms[:len(terms)-1]
				}
			}
			terms = append(terms, "NOT", q)
			continue
		}
		if len(terms) > 0 {
			last := terms[len(terms)-1]
			if last != "OR" && last != "AND" && last != "NOT" {
				terms = append(terms, "AND")
			}
		}
		terms = append(terms, q)
	}
	// Drop a trailing operator.
	for len(terms) > 0 && (terms[len(terms)-1] == "OR" || terms[len(terms)-1] == "AND") {
		terms = terms[:len(terms)-1]
	}
	return strings.Join(terms, " ")
}
