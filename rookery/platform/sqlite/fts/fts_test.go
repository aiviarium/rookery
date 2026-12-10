package fts

import "testing"

func TestTranslate(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"", ""},
		{"alpha", `"alpha"`},
		{"alpha beta", `"alpha" AND "beta"`},
		{`"alpha beta"`, `"alpha beta"`},
		{"alpha or beta", `"alpha" OR "beta"`},
		{"alpha -beta", `"alpha" NOT "beta"`},
		{`-"alpha beta"`, `NOT "alpha beta"`},
		{"or", ""},
		{"alpha or", `"alpha"`},
		{`say "hi"`, `"say" AND "hi"`},
	} {
		if got := Translate(c.in); got != c.want {
			t.Errorf("Translate(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
