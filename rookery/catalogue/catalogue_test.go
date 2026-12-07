package catalogue

import (
	"strings"
	"testing"
)

func TestCore(t *testing.T) {
	entries := Core()
	if len(entries) != 56 {
		t.Fatalf("Core has %d entries, want 56", len(entries))
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if e.ID == "" || e.Label == "" || e.Description == "" || e.Group == "" {
			t.Errorf("%+v: an entry needs an id, label, description and group", e)
		}
		if seen[e.ID] {
			t.Errorf("%s is in the catalogue twice", e.ID)
		}
		seen[e.ID] = true
		if !strings.Contains(e.ID, ":") {
			t.Errorf("%s has no source", e.ID)
		}
		if groupRank(e.Group) == len(groups) {
			t.Errorf("%s has group %q, which is not in the catalogue's order", e.ID, e.Group)
		}
		if strings.HasPrefix(e.ID, "apt:") && e.Size <= 0 {
			t.Errorf("%s has no installed size", e.ID)
		}
	}
	for _, id := range []string{"apt:gimp", "pipx:ruff", "npm:pnpm", "apt:libreoffice-writer"} {
		if !seen[id] {
			t.Errorf("Core has no %s", id)
		}
	}
}

func TestMatch(t *testing.T) {
	entries := Core()
	all := Match(entries, "", "", nil)
	if len(all) != len(entries) {
		t.Fatalf("Match with no filters has %d entries, want %d", len(all), len(entries))
	}
	if all[0].Group != "office" || all[0].Label != "Evince" {
		t.Fatalf("the first entry is %s %s, want an office entry ordered by label", all[0].Group, all[0].Label)
	}
	last := all[len(all)-1]
	if last.Group != "node" {
		t.Fatalf("the last entry is in %s, want node", last.Group)
	}

	if got := Match(entries, "GIMP", "", nil); len(got) != 1 || got[0].ID != "apt:gimp" {
		t.Fatalf("Match(GIMP) = %+v", got)
	}
	if got := Match(entries, "scanned", "", nil); len(got) != 1 || got[0].ID != "apt:ocrmypdf" {
		t.Fatalf("Match(scanned) = %+v, want OCRmyPDF's description", got)
	}
	if got := Match(entries, "", "cli", []string{"apt"}); len(got) != 20 {
		t.Fatalf("the cli group has %d apt entries, want 20", len(got))
	}
	if got := Match(entries, "", "", []string{"pipx"}); len(got) != 2 || got[0].ID != "pipx:ruff" || got[1].ID != "pipx:uv" {
		t.Fatalf("the pipx entries are %+v", got)
	}
	if got := Match(entries, "", "graphics", []string{"npm"}); len(got) != 0 {
		t.Fatalf("Match(graphics, npm) = %+v, want nothing", got)
	}
}

func TestMerge(t *testing.T) {
	core := []Entry{{ID: "apt:gimp", Label: "GIMP"}, {ID: "apt:inkscape", Label: "Inkscape"}}
	plugin := []Entry{{ID: "apt:gimp", Label: "GNU Image Manipulation Program"}, {ID: "recipe:studio/firefox", Label: "Firefox"}}
	got := Merge(core, plugin)
	if len(got) != 3 {
		t.Fatalf("Merge has %d entries, want 3", len(got))
	}
	if got[0].Label != "GNU Image Manipulation Program" {
		t.Fatalf("the plugin entry did not win: %+v", got[0])
	}
	if got[2].ID != "recipe:studio/firefox" {
		t.Fatalf("the plugin's new entry is %+v, want it last", got[2])
	}
	if core[0].Label != "GIMP" {
		t.Fatalf("Merge changed its input: %+v", core[0])
	}
}
