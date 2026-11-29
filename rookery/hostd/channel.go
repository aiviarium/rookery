package hostd

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/interfaces/idl"
)

// Limits of the channel.
const (
	ChannelRecent  = 1000
	ChannelMaxBody = 64 << 10
	ChannelMaxRead = 1000
	channelFile    = "channel.json"
	maxTopic       = 200
)

// chanMsg is a message on the host's channel. Its payload is kept as the CBOR of a
// Value, so it is stored as it came.
type chanMsg struct {
	ID      uint64    `json:"id"`
	Topic   string    `json:"topic"`
	At      time.Time `json:"at"`
	From    string    `json:"from"`
	Payload []byte    `json:"payload"`
	Keep    bool      `json:"keep"`
}

// channel holds the host's messages: the recent ones in memory, and the
// last kept message of each topic on disk.
type channel struct {
	path string
	now  func() time.Time
	t    *sval.Types
	c    *value.Codec

	mu     sync.Mutex
	next   uint64
	recent []chanMsg
	kept   map[string]chanMsg
	subs   map[chan chanMsg]bool
}

type channelState struct {
	Next uint64    `json:"next"`
	Kept []chanMsg `json:"kept"`
}

func (d *Daemon) openChannel() (*channel, error) {
	codec, err := d.t.Codec()
	if err != nil {
		return nil, err
	}
	ch := &channel{path: filepath.Join(d.layout.State, channelFile), now: d.o.Now, t: d.t, c: codec, next: 1,
		kept: map[string]chanMsg{}, subs: map[chan chanMsg]bool{}}
	var st channelState
	if err := readJSON(ch.path, &st); err != nil {
		return nil, err
	}
	if st.Next > 0 {
		ch.next = st.Next
	}
	for _, m := range st.Kept {
		ch.kept[m.Topic] = m
	}
	return ch, nil
}

func (ch *channel) saveLocked() error {
	st := channelState{Next: ch.next, Kept: []chanMsg{}}
	for _, m := range ch.kept {
		st.Kept = append(st.Kept, m)
	}
	sort.Slice(st.Kept, func(i, j int) bool { return st.Kept[i].ID < st.Kept[j].ID })
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return writeAtomic(ch.path, b, 0o600)
}

// validTopic checks a topic as publishers give it: parts of letters,
// digits, - _ . joined by /.
func validTopic(t string) error {
	if t == "" || len(t) > maxTopic {
		return fmt.Errorf("%w: a topic has 1 to %d characters", errInvalid, maxTopic)
	}
	for _, part := range strings.Split(t, "/") {
		if part == "" {
			return fmt.Errorf("%w: the topic %q has an empty part", errInvalid, t)
		}
		for _, r := range part {
			if !topicRune(r) {
				return fmt.Errorf("%w: the topic %q holds %q; use letters, digits, - _ . and /", errInvalid, t, r)
			}
		}
	}
	return nil
}

func topicRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.'
}

// publish adds a message whose payload is a Value already.
func (ch *channel) publish(from, topic string, payload any, keep bool) (chanMsg, error) {
	raw, err := ch.c.Encode(schema.Named(idl.TValue), payload)
	if err != nil {
		return chanMsg{}, fmt.Errorf("%w: the payload: %v", errInvalid, err)
	}
	if len(raw) > ChannelMaxBody {
		return chanMsg{}, fmt.Errorf("%w: a payload is at most %d bytes", errInvalid, ChannelMaxBody)
	}
	ch.mu.Lock()
	defer ch.mu.Unlock()
	m := chanMsg{ID: ch.next, Topic: topic, At: ch.now().UTC(), From: from, Payload: raw, Keep: keep}
	ch.next++
	ch.recent = append(ch.recent, m)
	if len(ch.recent) > ChannelRecent {
		ch.recent = ch.recent[len(ch.recent)-ChannelRecent:]
	}
	if keep {
		ch.kept[topic] = m
	}
	if err := ch.saveLocked(); err != nil {
		return m, err
	}
	for s := range ch.subs {
		select {
		case s <- m:
		default: // too slow: it ends and reads on from its position
			delete(ch.subs, s)
			close(s)
		}
	}
	return m, nil
}

// publishAs publishes from rookeryd itself, with a payload built from Go
// values.
func (ch *channel) publishAs(from, topic string, payload any, keep bool) {
	_, _ = ch.publish(from, topic, toValue(ch.t, payload), keep)
}

// toValue turns Go values into a Value.
func toValue(t *sval.Types, v any) value.Union {
	u := func(variant string, x any) value.Union { return t.MustUnion("Value", variant, x) }
	switch x := v.(type) {
	case nil:
		return u("null", nil)
	case value.Union:
		return x
	case bool:
		return u("bool", x)
	case int:
		return u("int", int64(x))
	case int64:
		return u("int", x)
	case uint64:
		return u("int", int64(x))
	case float64:
		return u("float", x)
	case string:
		return u("text", x)
	case []byte:
		return u("bytes", x)
	case time.Time:
		return u("time", x)
	case []string:
		l := []any{}
		for _, e := range x {
			l = append(l, toValue(t, e))
		}
		return u("list", l)
	case []any:
		l := []any{}
		for _, e := range x {
			l = append(l, toValue(t, e))
		}
		return u("list", l)
	case map[string]any:
		m := map[string]any{}
		for k, e := range x {
			m[k] = toValue(t, e)
		}
		return u("map", m)
	}
	return u("text", fmt.Sprint(v))
}

// since lists the messages after a position, or each topic's last kept
// message when there is none.
func (ch *channel) since(prefix string, after *uint64, limit int) []chanMsg {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	return ch.sinceLocked(prefix, after, limit)
}

func (ch *channel) sinceLocked(prefix string, after *uint64, limit int) []chanMsg {
	var out []chanMsg
	if after == nil {
		for _, m := range ch.kept {
			if strings.HasPrefix(m.Topic, prefix) {
				out = append(out, m)
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	} else {
		seen := map[uint64]bool{}
		for _, m := range ch.recent {
			if m.ID > *after && strings.HasPrefix(m.Topic, prefix) {
				out = append(out, m)
				seen[m.ID] = true
			}
		}
		for _, m := range ch.kept {
			if m.ID > *after && !seen[m.ID] && strings.HasPrefix(m.Topic, prefix) {
				out = append(out, m)
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (ch *channel) subscribe(prefix string, after *uint64) ([]chanMsg, chan chanMsg) {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	s := make(chan chanMsg, 256)
	ch.subs[s] = true
	return ch.sinceLocked(prefix, after, 0), s
}

func (ch *channel) unsubscribe(s chan chanMsg) {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	if ch.subs[s] {
		delete(ch.subs, s)
		close(s)
	}
}

func (d *Daemon) messageValue(m chanMsg) (value.Struct, error) {
	p, err := d.channel.c.Decode(schema.Named(idl.TValue), m.Payload)
	if err != nil {
		return nil, err
	}
	return d.t.MustStruct("ChannelMessage", map[string]any{"id": m.ID, "topic": m.Topic, "at": m.At, "from": m.From, "payload": p, "keep": m.Keep}), nil
}

func (d *Daemon) channelQuery(call *session.ServerCall) (string, *uint64, int, error) {
	f, err := d.input(call, "ChannelQuery")
	if err != nil {
		return "", nil, 0, err
	}
	var after *uint64
	if a, ok := f["after"].(uint64); ok {
		after = &a
	}
	limit := ChannelMaxRead
	if l := sval.Uint(f, "limit"); l > 0 && l < ChannelMaxRead {
		limit = int(l)
	}
	return sval.String(f, "topic"), after, limit, nil
}

func (d *Daemon) readChannel(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	prefix, after, limit, err := d.channelQuery(call)
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, m := range d.channel.since(prefix, after, limit) {
		v, err := d.messageValue(m)
		if err != nil {
			continue
		}
		out = append(out, v)
	}
	return out, nil
}

func (d *Daemon) listenChannel(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	prefix, after, _, err := d.channelQuery(call)
	if err != nil {
		return nil, err
	}
	replay, s := d.channel.subscribe(prefix, after)
	defer d.channel.unsubscribe(s)
	var last uint64
	send := func(m chanMsg) error {
		if m.ID <= last {
			return nil
		}
		last = m.ID
		v, err := d.messageValue(m)
		if err != nil {
			return nil
		}
		return call.Send(ctx, v)
	}
	for _, m := range replay {
		if err := send(m); err != nil {
			return nil, err
		}
	}
	for {
		select {
		case m, ok := <-s:
			if !ok {
				return nil, fmt.Errorf("%w: this listener fell behind; listen again after %d", errAborted, last)
			}
			if !strings.HasPrefix(m.Topic, prefix) {
				continue
			}
			if err := send(m); err != nil {
				return nil, err
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (d *Daemon) publishChannel(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "ChannelPublish")
	if err != nil {
		return nil, err
	}
	topic := sval.String(f, "topic")
	if err := validTopic(topic); err != nil {
		return nil, err
	}
	if strings.HasPrefix(topic, "rookery/") || topic == "rookery" {
		return nil, fmt.Errorf("%w: topics under rookery/ are rookeryd's own", errInvalid)
	}
	keep, _ := f["keep"].(bool)
	m, err := d.channel.publish(c.Principal, topic, f["payload"], keep)
	if err != nil {
		return nil, err
	}
	return d.messageValue(m)
}
