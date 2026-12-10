package term_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/term"
)

// golden is what xterm.js, the reference emulator, shows at a moment of a
// cast (testdata/xterm-screens.mjs writes them).
type golden struct {
	Lines []string `json:"lines"`
	Row   int      `json:"row"`
	Col   int      `json:"col"`
	Alt   bool     `json:"alt"`
}

func casts(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("testdata/casts/*.cast")
	if err != nil || len(files) < 7 {
		t.Fatalf("the recorded casts: %v %v", files, err)
	}
	sort.Strings(files)
	return files
}

func readCast(t *testing.T, path string) *term.Cast {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c, err := term.ReadCast(f)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return c
}

// replay feeds a cast's output to an emulator and calls at at each marker
// and once more at the end, named "end", with how many events went in.
func replay(t *testing.T, c *term.Cast, at func(name string, e *term.Emulator, n int)) {
	t.Helper()
	e := term.NewEmulator(c.Cols, c.Rows, nil)
	defer e.Close()
	for i, ev := range c.Events {
		feed(e, ev)
		if ev.Kind == "m" {
			at(ev.Data, e, i+1)
		}
	}
	at("end", e, len(c.Events))
}

func feed(e *term.Emulator, ev term.CastEvent) {
	switch ev.Kind {
	case "o":
		e.Write([]byte(ev.Data))
	case "r":
		if cols, rows, ok := ev.Size(); ok {
			e.Resize(cols, rows)
		}
	}
}

// upTo is an emulator fed a cast's first n events.
func upTo(c *term.Cast, n int) *term.Emulator {
	e := term.NewEmulator(c.Cols, c.Rows, nil)
	for _, ev := range c.Events[:n] {
		feed(e, ev)
	}
	return e
}

// The emulator shows what xterm.js shows at every marked moment of real
// programs: a shell with combining marks, wide characters and emoji, vim,
// less, top, nano, and Claude Code, whose titles carry UTF-8 that once
// ended up on the screen.
func TestCorpusMatchesXterm(t *testing.T) {
	for _, path := range casts(t) {
		name := strings.TrimSuffix(filepath.Base(path), ".cast")
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile(strings.TrimSuffix(path, ".cast") + ".screens.json")
			if err != nil {
				t.Fatal(err)
			}
			var want map[string]golden
			if err := json.Unmarshal(b, &want); err != nil {
				t.Fatal(err)
			}
			seen := 0
			replay(t, readCast(t, path), func(at string, e *term.Emulator, _ int) {
				w, ok := want[at]
				if !ok {
					t.Errorf("%s: no golden screen", at)
					return
				}
				seen++
				s := e.Screen(0)
				for i, line := range w.Lines {
					if got := s.Lines[i].Text(); got != strings.TrimRight(line, " ") {
						t.Errorf("%s row %d:\n got  %q\n want %q", at, i, got, strings.TrimRight(line, " "))
					}
				}
				if s.Cursor.Row != w.Row || s.Cursor.Col != w.Col || s.Alt != w.Alt {
					t.Errorf("%s: cursor %d,%d alt %v, want %d,%d alt %v", at, s.Cursor.Row, s.Cursor.Col, s.Alt, w.Row, w.Col, w.Alt)
				}
			})
			if seen != len(want) {
				t.Errorf("checked %d screens of %d", seen, len(want))
			}
		})
	}
}

// What Serialize writes draws the same terminal again: every row with its
// styles and links, the scrollback, the cursor, the modes and the title,
// and the primary screen behind an alternate one, which shows once the
// program leaves it.
func TestSerializeReproducesCorpus(t *testing.T) {
	for _, path := range casts(t) {
		name := strings.TrimSuffix(filepath.Base(path), ".cast")
		t.Run(name, func(t *testing.T) {
			c := readCast(t, path)
			replay(t, c, func(at string, e *term.Emulator, n int) {
				cols, rows := e.Size()
				f := term.NewEmulator(cols, rows, nil)
				defer f.Close()
				f.Write(e.Serialize(-1))
				if want, got := e.Screen(-1), f.Screen(-1); !reflect.DeepEqual(want, got) {
					t.Errorf("%s: the serialized screen differs:\n%s", at, diffScreens(want, got))
					return
				}
				if !e.Screen(0).Alt {
					return
				}
				// The program leaves the alternate screen: the viewer shows
				// the primary screen the program left.
				o := upTo(c, n)
				defer o.Close()
				leave := []byte("\x1b[?1049l")
				o.Write(leave)
				f.Write(leave)
				if want, got := o.Screen(-1), f.Screen(-1); !reflect.DeepEqual(want, got) {
					t.Errorf("%s, after leaving the alternate screen: differs:\n%s", at, diffScreens(want, got))
				}
			})
		})
	}
}

func diffScreens(a, b *term.Screen) string {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	var ma, mb map[string]any
	_ = json.Unmarshal(ja, &ma)
	_ = json.Unmarshal(jb, &mb)
	var fields []string
	for k := range mb {
		if !reflect.DeepEqual(ma[k], mb[k]) {
			fields = append(fields, k)
		}
	}
	for k := range ma {
		if _, ok := mb[k]; !ok {
			fields = append(fields, k)
		}
	}
	sort.Strings(fields)
	msg := "fields: " + strings.Join(fields, ", ")
	for i := range min(len(a.Lines), len(b.Lines)) {
		if !reflect.DeepEqual(a.Lines[i], b.Lines[i]) {
			la, _ := json.Marshal(a.Lines[i])
			lb, _ := json.Marshal(b.Lines[i])
			msg += "\n row " + strconv.Itoa(i) + ":\n  want " + string(la) + "\n  got  " + string(lb)
			break
		}
	}
	if len(a.History) != len(b.History) {
		msg += "\n history " + strconv.Itoa(len(a.History)) + " lines, got " + strconv.Itoa(len(b.History))
	}
	if a.Cursor != b.Cursor || a.Modes != b.Modes {
		msg += "\n cursor/modes " + string(mustJSON(a.Cursor)) + string(mustJSON(a.Modes)) + " got " + string(mustJSON(b.Cursor)) + string(mustJSON(b.Modes))
	}
	return msg
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }
