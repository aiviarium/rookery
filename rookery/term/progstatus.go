package term

import (
	"encoding/base64"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The Program Status Protocol (OSC 7501): a program reports idle, working,
// blocked, done or error for itself. This is a port of the parser in Orca
// (github.com/stablyai/orca, src/shared/program-status/protocol.ts, MIT;
// THIRD_PARTY_NOTICES.md), with its limits.

// ProgramStatusOSC is the OSC command number of the protocol.
const ProgramStatusOSC = 7501

// ProgramStatusQueryReply is the only thing a terminal writes back: it
// says which states and kinds it accepts. Programs that ask change how
// they draw, so only a terminal that reads the reports may send it.
const ProgramStatusQueryReply = "\x1b]7501;?:states=idle,working,done,blocked,error:kinds=permission,question,auth\x1b\\"

// ProgramStatusMaxBody is the most bytes a report's body may have: the
// protocol caps the whole sequence at 4096, and ESC ] 7501 ; and ESC \ take 9.
const ProgramStatusMaxBody = 4087

const (
	maxKeyBytes     = 16
	maxMsgEncoded   = 2732
	maxMsgDecoded   = 2048
	maxTitleEncoded = 256
	maxTitleDecoded = 192
	maxIDLength     = 128
	maxIDDepth      = 8
	maxAppBytes     = 32
)

// Program status states and kinds.
var (
	programStates = []string{"idle", "working", "done", "blocked", "error"}
	programKinds  = []string{"permission", "question", "auth"}
)

// ProgramStatusReport is one report. ID is empty for the program's own
// (root) record. State is one of the states or "clear".
type ProgramStatusReport struct {
	ID       string
	State    string
	Kind     string
	Progress *int
	App      string
	Title    string
	Msg      string
}

// ProgramStatusMessage is a parsed body: a query, or a report.
type ProgramStatusMessage struct {
	Query  bool
	Report ProgramStatusReport
}

var (
	keyRE      = regexp.MustCompile(`^[a-z]+$`)
	valueRE    = regexp.MustCompile(`^[A-Za-z0-9_.,+/=-]*$`)
	segmentRE  = regexp.MustCompile(`^[A-Za-z0-9_.+-]{1,32}$`)
	appRE      = regexp.MustCompile(`^[A-Za-z0-9_.+-]+$`)
	progressRE = regexp.MustCompile(`^0*([0-9]{1,3})$`)
	base64RE   = regexp.MustCompile(`^[A-Za-z0-9+/]*={0,2}$`)
)

func isOneOf(v string, list []string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func validProgramID(id string) bool {
	if len(id) > maxIDLength {
		return false
	}
	segs := strings.Split(id, "/")
	if len(segs) > maxIDDepth {
		return false
	}
	for _, s := range segs {
		if !segmentRE.MatchString(s) {
			return false
		}
	}
	return true
}

// hasControl reports a C0, DEL or C1 control character.
func hasControl(s string) bool {
	for _, r := range s {
		if r <= 0x1f || (r >= 0x7f && r <= 0x9f) {
			return true
		}
	}
	return false
}

// decodeProgramText decodes single-line base64 text, or reports false when
// the report must be discarded whole.
func decodeProgramText(encoded string, maxDecoded int) (string, bool) {
	if !base64RE.MatchString(encoded) {
		return "", false
	}
	unpadded := strings.TrimRight(encoded, "=")
	if len(unpadded)%4 == 1 {
		return "", false
	}
	b, err := base64.RawStdEncoding.DecodeString(unpadded)
	if err != nil || len(b) > maxDecoded || !utf8.Valid(b) {
		return "", false
	}
	text := string(b)
	if hasControl(text) {
		return "", false
	}
	return text, true
}

// IsProgramStatusQuery reports whether a body is the query.
func IsProgramStatusQuery(body string) bool { return strings.TrimSpace(body) == "?" }

// ParseProgramStatus parses the body between OSC 7501 ; and the string
// terminator. It reports false for what must be ignored: no state, a bad
// id, or a limit broken.
func ParseProgramStatus(body string) (ProgramStatusMessage, bool) {
	if len(body) > ProgramStatusMaxBody {
		return ProgramStatusMessage{}, false
	}
	if IsProgramStatusQuery(body) {
		return ProgramStatusMessage{Query: true}, true
	}
	pairs := map[string]string{}
	texts := map[string]string{}
	for _, pair := range strings.Split(body, ":") {
		eq := strings.Index(pair, "=")
		if eq == -1 {
			continue
		}
		key := strings.TrimSpace(pair[:eq])
		value := strings.TrimSpace(pair[eq+1:])
		// The caps hold per occurrence and before the grammar skip: a
		// broken one voids the report even if a duplicate follows.
		if len(key) > maxKeyBytes ||
			(key == "app" && len(value) > maxAppBytes) ||
			(key == "msg" && len(value) > maxMsgEncoded) ||
			(key == "title" && len(value) > maxTitleEncoded) ||
			(key == "id" && !validProgramID(value)) {
			return ProgramStatusMessage{}, false
		}
		// Malformed pairs are skipped; the rest of the report applies.
		if !keyRE.MatchString(key) || !valueRE.MatchString(value) {
			continue
		}
		if key == "msg" || key == "title" {
			limit := maxTitleDecoded
			if key == "msg" {
				limit = maxMsgDecoded
			}
			text, ok := decodeProgramText(value, limit)
			if !ok {
				return ProgramStatusMessage{}, false
			}
			texts[key] = text
			continue
		}
		pairs[key] = value
	}
	state, ok := pairs["state"]
	if !ok || (state != "clear" && !isOneOf(state, programStates)) {
		return ProgramStatusMessage{}, false
	}
	r := ProgramStatusReport{ID: pairs["id"], State: state}
	if kind := pairs["kind"]; state == "blocked" && isOneOf(kind, programKinds) {
		r.Kind = kind
	}
	if m := progressRE.FindStringSubmatch(pairs["progress"]); m != nil && (state == "working" || state == "blocked") {
		if n, err := strconv.Atoi(m[1]); err == nil && n <= 100 {
			r.Progress = &n
		}
	}
	if app := pairs["app"]; app != "" && appRE.MatchString(app) {
		r.App = app
	}
	r.Msg, r.Title = texts["msg"], texts["title"]
	return ProgramStatusMessage{Report: r}, true
}
