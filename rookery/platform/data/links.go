package data

import (
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/jobs"
)

// The sizes of links and of the pages of them.
const (
	// MaxLabel is the longest label of a link, in characters.
	MaxLabel = 100
	// DefaultLinks is the page of SpaceLinks when the query names none, and
	// MaxLinks the longest.
	DefaultLinks = 100
	MaxLinks     = 1000
)

// Link is a space's reference to a resource that belongs with it, such as
// host://<id> (storage.access.link).
type Link struct {
	Space     [16]byte
	URI       string
	Label     string
	CreatedBy string
	CreatedAt time.Time
}

// NewLink is a resource to link to a space, or a new label for its link.
type NewLink struct {
	Space [16]byte
	URI   string
	Label string
}

// LinkQuery selects links: those of Space, those to URI in the spaces the
// actor may view, or both. Scheme keeps those whose resource has it.
type LinkQuery struct {
	Space  *[16]byte
	URI    string
	Scheme string
	// Limit is the page's size: DefaultLinks when 0, at most MaxLinks.
	Limit int
	// After is Next of the page before.
	After string
}

// LinkPage is a page of links by space, then by URI.
type LinkPage struct {
	Links []Link
	Next  string // "" on the last page
}

// CheckLink checks a link to make, and returns it with its label trimmed.
func CheckLink(n NewLink) (NewLink, error) {
	if err := jobs.CheckResource(n.URI); err != nil {
		return n, err
	}
	n.Label = strings.TrimSpace(n.Label)
	if utf8.RuneCountInString(n.Label) > MaxLabel || strings.ContainsRune(n.Label, 0) {
		return n, fmt.Errorf("a link's label is at most %d characters: %w", MaxLabel, api.ErrInvalid)
	}
	return n, nil
}

// CheckLinkQuery checks a query and gives it its page size.
func CheckLinkQuery(q LinkQuery) (LinkQuery, error) {
	if q.Space == nil && q.URI == "" {
		return q, fmt.Errorf("name a space or a resource to read the links of: %w", api.ErrInvalid)
	}
	if q.URI != "" {
		if err := jobs.CheckResource(q.URI); err != nil {
			return q, err
		}
	}
	if q.Scheme != "" {
		if err := jobs.CheckResource(q.Scheme + "://x"); err != nil {
			return q, fmt.Errorf("%q is not a scheme such as host: %w", q.Scheme, api.ErrInvalid)
		}
	}
	if q.Limit <= 0 {
		q.Limit = DefaultLinks
	}
	q.Limit = min(q.Limit, MaxLinks)
	return q, nil
}

// LinkPos is a place in the order of links, which a cursor names.
type LinkPos struct {
	Space [16]byte
	URI   string
}

// Cursor is the position as the cursor after it: the space's 32 hex
// digits, then the URI.
func (p LinkPos) Cursor() string { return hex.EncodeToString(p.Space[:]) + p.URI }

// ParseLinkCursor reads a cursor; nil for the start.
func ParseLinkCursor(s string) (*LinkPos, error) {
	if s == "" {
		return nil, nil
	}
	var p LinkPos
	if len(s) < 33 {
		return nil, fmt.Errorf("a cursor of links comes from the page before: %w", api.ErrInvalid)
	}
	if _, err := hex.Decode(p.Space[:], []byte(s[:32])); err != nil {
		return nil, fmt.Errorf("a cursor of links comes from the page before: %w", api.ErrInvalid)
	}
	p.URI = s[32:]
	return &p, nil
}

// PageLinks fills a page of links. read answers the next n links of the
// query after a position, raw and in order; visible keeps those the caller
// may see, and is nil when all are. It reads on while the page is not full
// and links are left, so a page is short only at the end.
func PageLinks(q LinkQuery, read func(after *LinkPos, n int) ([]Link, error), visible func([]Link) ([]Link, error)) (LinkPage, error) {
	after, err := ParseLinkCursor(q.After)
	if err != nil {
		return LinkPage{}, err
	}
	var out []Link
	// One more than the page, to know whether another page follows.
	for want := q.Limit + 1; len(out) < want; {
		raw, err := read(after, want)
		if err != nil {
			return LinkPage{}, err
		}
		kept := raw
		if visible != nil {
			if kept, err = visible(raw); err != nil {
				return LinkPage{}, err
			}
		}
		out = append(out, kept...)
		if len(raw) < want {
			break
		}
		after = &LinkPos{Space: raw[len(raw)-1].Space, URI: raw[len(raw)-1].URI}
	}
	var page LinkPage
	if len(out) > q.Limit {
		out = out[:q.Limit]
		page.Next = LinkPos{Space: out[q.Limit-1].Space, URI: out[q.Limit-1].URI}.Cursor()
	}
	page.Links = out
	return page, nil
}
