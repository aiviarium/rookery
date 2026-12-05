package term

import (
	"encoding/base64"
	"reflect"
	"strings"
	"testing"
)

// These are the cases of Orca's protocol.test.ts (MIT; see
// THIRD_PARTY_NOTICES.md), for the Go port.

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func report(t *testing.T, body string) (ProgramStatusReport, bool) {
	t.Helper()
	m, ok := ParseProgramStatus(body)
	if ok && m.Query {
		t.Fatalf("%q parsed as a query", body)
	}
	return m.Report, ok
}

func wantReport(t *testing.T, body string, want ProgramStatusReport) {
	t.Helper()
	got, ok := report(t, body)
	if !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("%.80q = %+v, %v; want %+v", body, got, ok, want)
	}
}

func wantIgnored(t *testing.T, body string) {
	t.Helper()
	if m, ok := ParseProgramStatus(body); ok {
		t.Errorf("%.80q parsed as %+v; want it ignored", body, m)
	}
}

func TestProgramStatusSpecExample(t *testing.T) {
	msg := "Apply 3 to add, 1 to change, 0 to destroy?"
	wantReport(t, "state=blocked:kind=permission:app=terraform:msg="+b64(msg),
		ProgramStatusReport{State: "blocked", Kind: "permission", App: "terraform", Msg: msg})
}

func TestProgramStatusDecodesUnpaddedUTF8(t *testing.T) {
	enc := strings.TrimRight(b64("déjà vu ✓"), "=")
	wantReport(t, "state=done:msg="+enc, ProgramStatusReport{State: "done", Msg: "déjà vu ✓"})
}

func TestProgramStatusIgnoresBadStateOrID(t *testing.T) {
	wantIgnored(t, "app=x")
	wantIgnored(t, "state=paused")
	wantIgnored(t, "state=working:id=a//b")
	wantIgnored(t, "state=working:id="+strings.Repeat("a/", 8)+"a")
}

func TestProgramStatusDiscardsOverLimits(t *testing.T) {
	wantIgnored(t, "state=working:"+strings.Repeat("k", 17)+"=v")
	wantIgnored(t, "state=done:msg="+b64(strings.Repeat("x", 2049))+":msg="+b64("ok"))
	wantIgnored(t, "state=done:title="+b64(strings.Repeat("t", 193))+":title=e")
	wantIgnored(t, "state=clear:app="+strings.Repeat("a", 33))
	wantIgnored(t, "state=clear:id="+strings.Repeat("a", 129)+":id=ok")
}

func TestProgramStatusOverLimitTextOutsideGrammar(t *testing.T) {
	wantIgnored(t, "state=done:title="+strings.Repeat("t", 256)+"!")
	wantIgnored(t, "state=done:msg="+strings.Repeat("m", 2732)+"!")
	wantReport(t, "state=done:title="+strings.Repeat("t", 255)+"!", ProgramStatusReport{State: "done"})
}

func TestProgramStatusCapsInBytes(t *testing.T) {
	idle := ProgramStatusReport{State: "idle"}
	wantReport(t, "state=idle:"+strings.Repeat("é", 8)+"=v", idle)
	wantIgnored(t, "state=idle:"+strings.Repeat("é", 8)+"k=v")
	wantReport(t, "state=idle:app="+strings.Repeat("é", 16), idle)
	wantIgnored(t, "state=idle:app="+strings.Repeat("é", 16)+"a")
	wantReport(t, "state=idle:title="+strings.Repeat("é", 128), idle)
	wantIgnored(t, "state=idle:title="+strings.Repeat("é", 128)+"a")
}

func TestProgramStatusBodyCap(t *testing.T) {
	atCap := "state=idle:x=" + strings.Repeat("é", 2037)
	if len(atCap) != ProgramStatusMaxBody {
		t.Fatalf("the body is %d bytes", len(atCap))
	}
	if _, ok := ParseProgramStatus(atCap); !ok {
		t.Error("a body at the cap was ignored")
	}
	wantIgnored(t, atCap+"a")
}

func TestProgramStatusSkipsMalformedPairs(t *testing.T) {
	wantReport(t, " state = idle :junk:K=v:app=a:app=b:x=has space", ProgramStatusReport{State: "idle", App: "b"})
}

func TestProgramStatusKindAndProgress(t *testing.T) {
	forty, fifty, zero := 40, 50, 0
	wantReport(t, "state=working:kind=permission:progress=40", ProgramStatusReport{State: "working", Progress: &forty})
	wantReport(t, "state=working:progress=101", ProgramStatusReport{State: "working"})
	wantReport(t, "state=working:progress=0050", ProgramStatusReport{State: "working", Progress: &fifty})
	wantReport(t, "state=blocked:progress=000", ProgramStatusReport{State: "blocked", Progress: &zero})
	wantReport(t, "state=working:progress=0101", ProgramStatusReport{State: "working"})
	wantReport(t, "state=done:progress=50", ProgramStatusReport{State: "done"})
	wantReport(t, "state=blocked:kind=unknown", ProgramStatusReport{State: "blocked"})
	wantReport(t, "state=blocked:kind=auth", ProgramStatusReport{State: "blocked", Kind: "auth"})
}

func TestProgramStatusBadText(t *testing.T) {
	wantIgnored(t, "state=done:msg="+b64("two\nlines"))
	wantIgnored(t, "state=done:title="+b64("\u0085"))
	wantIgnored(t, "state=done:msg=a-b_")
	wantIgnored(t, "state=done:msg=abcde")
	// Out-of-charset bytes make a malformed pair, which is skipped.
	wantReport(t, "state=done:msg=@@@@", ProgramStatusReport{State: "done"})
	wantIgnored(t, "state=done:msg="+base64.StdEncoding.EncodeToString([]byte{0xff, 0xfe}))
}

func TestProgramStatusTextLimits(t *testing.T) {
	for body, ok := range map[string]bool{
		"state=done:title=" + b64(strings.Repeat("t", 192)): true,
		"state=done:title=" + b64(strings.Repeat("t", 193)): false,
		"state=done:msg=" + b64(strings.Repeat("m", 2048)):  true,
		"state=done:msg=" + b64(strings.Repeat("m", 2049)):  false,
	} {
		if _, got := ParseProgramStatus(body); got != ok {
			t.Errorf("%.40q: accepted %v, want %v", body, got, ok)
		}
	}
}

func TestProgramStatusClear(t *testing.T) {
	wantReport(t, "state=clear", ProgramStatusReport{State: "clear"})
	wantReport(t, "state=clear:id=build/test", ProgramStatusReport{State: "clear", ID: "build/test"})
}

func TestProgramStatusQuery(t *testing.T) {
	for _, body := range []string{"?", " ? "} {
		if m, ok := ParseProgramStatus(body); !ok || !m.Query {
			t.Errorf("%q is not a query", body)
		}
	}
	wantIgnored(t, "??")
}

func TestProgramStatusReplyIsExact(t *testing.T) {
	want := "\x1b]7501;?:states=idle,working,done,blocked,error:kinds=permission,question,auth\x1b\\"
	if ProgramStatusQueryReply != want {
		t.Errorf("reply = %q", ProgramStatusQueryReply)
	}
}

func TestEmulatorHandleOSC(t *testing.T) {
	e := NewEmulator(20, 5, nil)
	defer e.Close()
	var got []string
	e.HandleOSC(ProgramStatusOSC, func(b []byte) { got = append(got, string(b)) })
	e.Write([]byte("a\x1b]7501;state=idle\x1b\\b\x1b]7501;?\x07"))
	if !reflect.DeepEqual(got, []string{"state=idle", "?"}) {
		t.Errorf("handled %q", got)
	}
	big := "state=idle:x=" + strings.Repeat("é", 2037)
	got = nil
	e.Write([]byte("\x1b]7501;" + big + "\x1b\\"))
	if len(got) != 1 || got[0] != big {
		t.Errorf("a body at the cap came as %d bytes", len(got))
	}
}
