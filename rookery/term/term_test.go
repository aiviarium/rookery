package term_test

import (
	"bytes"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/aiviarium/rookery/rookery/term"
)

func emulate(t *testing.T, cols, rows int, out string) *term.Emulator {
	t.Helper()
	e := term.NewEmulator(cols, rows, nil)
	t.Cleanup(e.Close)
	e.Write([]byte(out))
	return e
}

// again is a fresh emulator fed e's serialization.
func again(t *testing.T, e *term.Emulator) *term.Emulator {
	t.Helper()
	cols, rows := e.Size()
	return emulate(t, cols, rows, string(e.Serialize(-1)))
}

func sameScreen(t *testing.T, e *term.Emulator) {
	t.Helper()
	if want, got := e.Screen(-1), again(t, e).Screen(-1); !reflect.DeepEqual(want, got) {
		t.Fatalf("serialized:\n%s", diffScreens(want, got))
	}
}

// A title with UTF-8 whose bytes include 0x9C, which a byte parser takes
// for ST, stays a title and does not reach the screen.
func TestTitleWithUTF8(t *testing.T) {
	for _, title := range []string{"✳ Claude Code", "⠂ working", "é", "日本"} {
		for _, end := range []string{"\a", "\x1b\\"} {
			e := emulate(t, 40, 3, "\x1b]0;"+title+end+"ok")
			if e.Title() != title || e.Screen(0).Lines[0].Text() != "ok" {
				t.Fatalf("%q: title %q, screen %q", title, e.Title(), e.Screen(0).Text())
			}
		}
	}
}

// The kitty keyboard protocol's flags are kept per screen, answered when
// asked, and set again on a viewer.
func TestKittyKeyboardFlags(t *testing.T) {
	var mu sync.Mutex
	var replies bytes.Buffer
	got := make(chan struct{}, 8)
	e := term.NewEmulator(20, 4, func(p []byte) {
		mu.Lock()
		replies.Write(p)
		mu.Unlock()
		got <- struct{}{}
	})
	defer e.Close()
	e.Write([]byte("\x1b[>1u\x1b[>3u"))
	if m := e.Modes(); m.Kitty != 3 {
		t.Fatalf("pushed: %d", m.Kitty)
	}
	e.Write([]byte("\x1b[?u"))
	<-got
	mu.Lock()
	if replies.String() != "\x1b[?3u" {
		t.Fatalf("the query's answer: %q", replies.String())
	}
	mu.Unlock()
	e.Write([]byte("\x1b[?1049h"))
	if m := e.Modes(); m.Kitty != 0 {
		t.Fatalf("the alternate screen has a stack of its own: %d", m.Kitty)
	}
	e.Write([]byte("\x1b[>9u\x1b[=4;2u"))
	if m := e.Modes(); m.Kitty != 13 {
		t.Fatalf("or'd: %d", m.Kitty)
	}
	if again(t, e).Modes().Kitty != 13 {
		t.Fatal("a viewer does not get the flags")
	}
	e.Write([]byte("\x1b[?1049l\x1b[<u"))
	if m := e.Modes(); m.Kitty != 1 {
		t.Fatalf("popped on the primary screen: %d", m.Kitty)
	}
	e.Write([]byte("\x1bc"))
	if m := e.Modes(); m.Kitty != 0 {
		t.Fatalf("after a reset: %d", m.Kitty)
	}
}

// Serialize keeps what plain text would lose: colors of every kind,
// attributes, links, the scroll region, the saved cursor, origin mode, a
// cursor waiting to wrap, line drawing and the cursor's shape.
func TestSerializeState(t *testing.T) {
	cases := map[string]string{
		"colors":       "\x1b[1;3;4:3;38;2;10;200;120;48;5;208;58;5;9mstyled\x1b[0m \x1b[31;102mbasic\x1b[0m \x1b[2;5;7;8;9mrest",
		"links":        "\x1b]8;id=a;https://example.com/x\x1b\\linked\x1b]8;;\x1b\\ plain",
		"region":       "\x1b[2;4r\x1b[3;2Hin region",
		"saved":        "\x1b[2;5H\x1b[32m\x1b7\x1b[0m\x1b[4;1Hmoved",
		"origin":       "\x1b[2;4r\x1b[?6h\x1b[2;3Horigin",
		"pending wrap": strings.Repeat("x", 20),
		"line drawing": "\x1b(0lqqk\x1b(B ok \x1b(0",
		"cursor":       "\x1b[5 q\x1b[?25lhidden bar",
		"modes":        "\x1b[?1h\x1b=\x1b[?2004h\x1b[?1002h\x1b[?1006h\x1b[?1004h\x1b[>4;2m\x1b[4h\x1b[?7l",
		"wide":         "界界界界界界界界界 x",
		"combining":    "e\u0301 a\u0308 👨\u200d👩\u200d👧 🇩🇪",
		"scrollback":   strings.Repeat("a line\r\n", 30) + "last",
	}
	for name, out := range cases {
		t.Run(name, func(t *testing.T) {
			e := emulate(t, 20, 6, out)
			sameScreen(t, e)
			// What comes next lands where it would have.
			f := again(t, e)
			for _, g := range []*term.Emulator{e, f} {
				g.Write([]byte("Z\x1b8R\x1b[Bqx\r\nnext"))
			}
			if want, got := e.Screen(-1), f.Screen(-1); !reflect.DeepEqual(want, got) {
				t.Fatalf("after more output:\n%s", diffScreens(want, got))
			}
		})
	}
}

func TestEncodeKeys(t *testing.T) {
	cases := []struct {
		keys  []string
		modes term.Modes
		want  string
	}{
		{[]string{"a", "shift+a", "enter", "tab", "shift+tab", "esc", "backspace", "space"}, term.Modes{}, "aA\r\t\x1b[Z\x1b\x7f "},
		{[]string{"ctrl+c", "ctrl+[", "alt+x", "ctrl+alt+d"}, term.Modes{}, "\x03\x1b\x1bx\x1b\x04"},
		{[]string{"up", "down", "right", "left", "home", "end"}, term.Modes{}, "\x1b[A\x1b[B\x1b[C\x1b[D\x1b[H\x1b[F"},
		{[]string{"up", "home"}, term.Modes{AppCursor: true}, "\x1bOA\x1bOH"},
		{[]string{"shift+up", "ctrl+right"}, term.Modes{AppCursor: true}, "\x1b[1;2A\x1b[1;5C"},
		{[]string{"pgup", "delete", "f1", "f5", "f12", "ctrl+f5"}, term.Modes{}, "\x1b[5~\x1b[3~\x1bOP\x1b[15~\x1b[24~\x1b[15;5~"},
		{[]string{"enter"}, term.Modes{Newline: true}, "\r\n"},
		// The kitty protocol: esc and modified keys as CSI u, plain text
		// as it is.
		{[]string{"esc", "ctrl+c", "a", "enter", "shift+enter", "alt+x"}, term.Modes{Kitty: 1}, "\x1b[27u\x1b[99;5ua\r\x1b[13;2u\x1b[120;3u"},
		{[]string{"a", "enter"}, term.Modes{Kitty: 8}, "\x1b[97u\x1b[13u"},
		{[]string{"+"}, term.Modes{}, "+"},
	}
	for _, c := range cases {
		got, err := term.EncodeKeys(c.keys, c.modes)
		if err != nil || string(got) != c.want {
			t.Errorf("%v in %+v: %q, want %q (%v)", c.keys, c.modes, got, c.want, err)
		}
	}
	for _, bad := range []string{"hyper+a", "nokey", "f13", ""} {
		if _, err := term.EncodeKeys([]string{bad}, term.Modes{}); err == nil {
			t.Errorf("%q is a key", bad)
		}
	}
	if p := string(term.Paste("a\x1bb\nc", term.Modes{BracketedPaste: true})); p != "\x1b[200~ab\nc\x1b[201~" {
		t.Errorf("a bracketed paste: %q", p)
	}
	if p := string(term.Paste("a\r\nb\nc", term.Modes{})); p != "a\rb\rc" {
		t.Errorf("a plain paste: %q", p)
	}
}

func TestPlain(t *testing.T) {
	in := "\x1b[1mbold\x1b[0m \x1b]0;title\a\x1b]8;;http://x\x1b\\link\x1b]8;;\x1b\\\r\n\ttab\x1b(Bdone\x07"
	if got := string(term.Plain([]byte(in))); got != "bold link\n\ttabdone" {
		t.Fatalf("plain: %q", got)
	}
}

// The ring keeps the last bytes with their offsets.
func TestRing(t *testing.T) {
	r := term.NewRing(10)
	for i := 0; i < 5; i++ {
		r.Write([]byte("line" + string(rune('a'+i)) + "\n"))
	}
	if r.Total() != 30 || r.First() != 20 {
		t.Fatalf("total %d, first %d", r.Total(), r.First())
	}
	if d, from, next := r.Since(0, 0); string(d) != "ned\nlinee\n" || from != 20 || next != 30 {
		t.Fatalf("since 0: %q %d %d", d, from, next)
	}
	if d, from, next := r.Since(25, 3); string(d) != "ine" || from != 25 || next != 28 {
		t.Fatalf("since 25: %q %d %d", d, from, next)
	}
	if d, from, _ := r.Tail(1, 0); string(d) != "linee\n" || from != 24 {
		t.Fatalf("tail: %q %d", d, from)
	}
}
