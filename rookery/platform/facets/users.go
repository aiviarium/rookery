package facets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/platform/api"
)

// needAdmin refuses a caller that is no administrator.
func needAdmin(c caller) error {
	if c.admin {
		return nil
	}
	return session.Errorf(status.PermissionDenied, "only administrators may do this")
}

// ---- users

type usersFacet struct{ base }

func buildUsers(d Deps) (*node.Facet, error) {
	f := &usersFacet{newBase(d, interfaces.Users, "rookery.users")}
	return f.bind(interfaces.Users, "rookery.users", map[string]handler{
		"Users.me":            f.me,
		"Users.list":          f.list,
		"Users.get":           f.get,
		"Users.search":        f.search,
		"Users.setDisabled":   f.setDisabled,
		"Users.ensure":        f.ensure,
		"Users.updateMe":      f.updateMe,
		"Groups.groups":       f.groups,
		"Groups.createGroup":  f.createGroup,
		"Groups.deleteGroup":  f.deleteGroup,
		"Groups.addMember":    f.addMember,
		"Groups.removeMember": f.removeMember,
		"Groups.members":      f.members,
	})
}

func (f *usersFacet) userOut(u api.User) value.Struct {
	return f.mustStruct("User", map[string]any{"id": value.UUID(u.ID), "principal": u.Principal, "name": u.Name,
		"email": opt(u.Email), "disabled": u.Disabled, "groups": uuidsOut(u.Groups), "createdAt": u.CreatedAt,
		"lastSeenAt": optTime(u.LastSeenAt), "login": opt(u.Login), "handle": opt(u.Handle), "pronouns": opt(u.Pronouns), "avatar": avatarOut(u.Avatar)})
}

// userOutFor returns a person as c may see them: administrators and the
// person themselves see everything; other callers see only public fields.
func (f *usersFacet) userOutFor(c caller, u api.User) value.Struct {
	if c.admin || u.Principal == c.Principal {
		return f.userOut(u)
	}
	return f.mustStruct("User", map[string]any{"id": value.UUID(u.ID), "principal": u.Principal, "name": u.Name,
		"disabled": u.Disabled, "groups": []any{}, "createdAt": u.CreatedAt,
		"handle": opt(u.Handle), "pronouns": opt(u.Pronouns), "avatar": avatarOut(u.Avatar)})
}

func (f *usersFacet) usersOutFor(c caller, us []api.User) []any {
	out := make([]any, len(us))
	for i, u := range us {
		out[i] = f.userOutFor(c, u)
	}
	return out
}

func (f *usersFacet) groupOut(g api.Group) value.Struct {
	return f.mustStruct("Group", map[string]any{"id": value.UUID(g.ID), "principal": g.Principal, "name": g.Name,
		"description": opt(g.Description), "builtin": g.Builtin, "members": uint64(g.Members)})
}

// me is the calling person. Their personal space is their own id.
func (f *usersFacet) me(ctx context.Context, _ *session.ServerCall, c caller) (any, error) {
	person, err := c.person()
	if err != nil {
		return nil, err
	}
	u, err := f.d.Platform.Users().GetByPrincipal(ctx, person)
	if err != nil {
		return nil, err
	}
	return f.mustStruct("Me", map[string]any{"user": f.userOut(u), "admin": c.admin, "personalSpace": value.UUID(u.ID)}), nil
}

func (f *usersFacet) list(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := f.input(call, "UserQuery")
	if err != nil {
		return nil, err
	}
	page, err := f.d.Platform.Users().List(ctx, api.UserQuery{IncludeDisabled: c.admin && in["includeDisabled"] == true,
		Limit: int(min(sval.Uint(in, "limit"), 500)), After: cursorIn(in["after"])})
	if err != nil {
		return nil, err
	}
	return f.mustStruct("UserPage", map[string]any{"users": f.usersOutFor(c, page.Users), "next": cursorOut(page.Next)}), nil
}

func (f *usersFacet) idInput(call *session.ServerCall, what string) ([16]byte, error) {
	in, err := call.Input()
	if err != nil {
		return [16]byte{}, err
	}
	id, ok := uuidIn(in)
	if !ok {
		return id, invalid("a %s id is a UUID", what)
	}
	return id, nil
}

func (f *usersFacet) notFound(what string, id [16]byte, err error) error {
	if errors.Is(err, api.ErrNotFound) {
		return f.t.NotFound(what, hex.EncodeToString(id[:]))
	}
	return err
}

func (f *usersFacet) get(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	id, err := f.idInput(call, "person's")
	if err != nil {
		return nil, err
	}
	u, err := f.d.Platform.Users().Get(ctx, id)
	if err != nil {
		return nil, f.notFound("person", id, err)
	}
	return f.userOutFor(c, u), nil
}

// matchesPublic reports whether every search word appears in a person's
// public name or handle, so non-admins do not probe email or login.
func matchesPublic(u api.User, text string) bool {
	text = strings.TrimPrefix(strings.TrimSpace(strings.ToLower(text)), "@")
	words := strings.Fields(text)
	if len(words) == 0 {
		return false
	}
	name := u.Name
	if name == "" {
		name = subjectOf(u.Principal)
	}
	hay := strings.ToLower(u.Handle + " " + name)
	for _, w := range words {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

func (f *usersFacet) search(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := f.input(call, "UserSearch")
	if err != nil {
		return nil, err
	}
	text, limit := sval.String(in, "text"), int(min(sval.Uint(in, "limit"), 100))
	if limit == 0 {
		limit = 10
	}
	members, err := f.spaceMembers(ctx, c)
	if err != nil {
		return nil, err
	}
	// Non-admins filter out email-only matches and guests filter to
	// space members, so ask for more and keep those.
	ask := limit
	if !c.admin {
		ask = 100
	}
	us, err := f.d.Platform.Users().Search(ctx, text, ask)
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, u := range us {
		if len(out) == limit {
			break
		}
		if !c.admin && !matchesPublic(u, text) {
			continue
		}
		if !c.guest || members.has(u) {
			out = append(out, f.userOutFor(c, u))
		}
	}
	for _, g := range members.guests(text) {
		if len(out) == limit {
			break
		}
		if g != c.Principal {
			out = append(out, f.guestOut(g))
		}
	}
	return out, nil
}

// GuestID is a guest's id, made from their principal: a guest has no
// record, and a mention names them by it like anyone else.
func GuestID(principal string) [16]byte {
	sum := sha256.Sum256([]byte("rookery.guest\x00" + principal))
	var id [16]byte
	copy(id[:], sum[:16])
	id[6] = id[6]&0x0f | 0x80 // UUID version 8: made by the application
	id[8] = id[8]&0x3f | 0x80
	return id
}

// guestOut is a guest from another hub as a User: their subject is all
// the name this server knows.
func (f *usersFacet) guestOut(principal string) value.Struct {
	hub, sub, _ := api.GuestOf(principal)
	return f.mustStruct("User", map[string]any{"id": value.UUID(GuestID(principal)), "principal": principal, "name": sub,
		"disabled": false, "groups": []any{}, "createdAt": time.Time{}, "hub": hub})
}

// members are who belongs to some spaces: the principals granted on them
// or on the spaces they sit in, and their owners.
type members struct {
	principals map[string]bool
	groups     map[[16]byte]bool
	everyone   bool
}

// has reports whether one of the server's people is a member.
func (m members) has(u api.User) bool {
	if m.everyone || m.principals[u.Principal] {
		return true
	}
	for _, g := range u.Groups {
		if m.groups[g] {
			return true
		}
	}
	return false
}

// guests are the guests among the members whose subject or hub contain
// text, in order.
func (m members) guests(text string) []string {
	text = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(text)), "@")
	if text == "" {
		return nil
	}
	var out []string
	for p := range m.principals {
		hub, sub, ok := api.GuestOf(p)
		if ok && (strings.Contains(strings.ToLower(sub), text) || strings.Contains(strings.ToLower(hub), text)) {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// spaceMembers are the members of the spaces the caller can view.
func (f *usersFacet) spaceMembers(ctx context.Context, c caller) (members, error) {
	m := members{principals: map[string]bool{}, groups: map[[16]byte]bool{}}
	if f.d.Data == nil {
		return m, nil
	}
	ss, err := f.d.Data.Spaces(ctx, c.Actor)
	if err != nil {
		return m, err
	}
	var groupNames []string
	for _, s := range ss {
		g, err := f.d.Platform.Access().Grants(ctx, SpaceURI(s.ID))
		if err != nil {
			return m, err
		}
		m.principals[g.Owner] = true
		for _, x := range append(g.Grants, g.Inherited...) {
			switch {
			case x.Principal == "*":
				m.everyone = true
			case strings.HasPrefix(x.Principal, "group:"):
				groupNames = append(groupNames, x.Principal)
			default:
				m.principals[x.Principal] = true
			}
		}
	}
	if len(groupNames) > 0 {
		gs, err := f.d.Platform.Users().Groups(ctx)
		if err != nil {
			return m, err
		}
		for _, g := range gs {
			if slices.Contains(groupNames, g.Principal) {
				m.groups[g.ID] = true
			}
		}
	}
	return m, nil
}

// updateMe changes the calling person's own handle or pronouns.
func (f *usersFacet) updateMe(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	person, err := c.person()
	if err != nil {
		return nil, err
	}
	in, err := f.input(call, "ProfileUpdate")
	if err != nil {
		return nil, err
	}
	u, err := f.d.Platform.Users().GetByPrincipal(ctx, person)
	if err != nil {
		return nil, err
	}
	var ch api.ProfileChange
	if s, ok := in["name"].(string); ok {
		ch.Name = &s
	}
	if s, ok := in["handle"].(string); ok {
		ch.Handle = &s
	}
	if s, ok := in["pronouns"].(string); ok {
		ch.Pronouns = &s
	}
	if id, ok := uuidIn(in["avatar"]); ok {
		if err := f.checkAvatar(ctx, person, id); err != nil {
			return nil, err
		}
		ch.Avatar = &id
	} else if in["removeAvatar"] == true {
		ch.Avatar = &[16]byte{}
	}
	u, err = f.d.Platform.Users().SetProfile(ctx, u.ID, ch)
	if err != nil {
		return nil, err
	}
	f.indexPerson(ctx, u)
	return f.userOut(u), nil
}

func avatarOut(id *[16]byte) any {
	if id == nil {
		return nil
	}
	return value.UUID(*id)
}

// MaxAvatar is the largest picture a person may have, in bytes.
const MaxAvatar = 1 << 20

// avatarTypes are the media types of pictures: those a browser draws in
// an img, and no SVG, which could carry script.
var avatarTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/webp": true, "image/gif": true}

// checkAvatar checks a blob can be a person's picture: they put it, and
// it is a small image.
func (f *usersFacet) checkAvatar(ctx context.Context, person string, id [16]byte) error {
	if f.d.Blobs == nil {
		return invalid("this server keeps no blobs, so no pictures")
	}
	b, err := f.d.Blobs.Get(ctx, id)
	if err != nil || b.CreatedBy != person {
		return invalid("a picture is a blob you put")
	}
	if !avatarTypes[strings.ToLower(b.ContentType)] {
		return invalid("a picture is a PNG, JPEG, WebP or GIF image, not %s", b.ContentType)
	}
	if b.Size > MaxAvatar {
		return invalid("a picture is at most 1 MiB")
	}
	return nil
}

func (f *usersFacet) ensure(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	if err := needAdmin(c); err != nil {
		return nil, err
	}
	in, err := f.input(call, "EnsureUser")
	if err != nil {
		return nil, err
	}
	p := sval.String(in, "principal")
	u, err := f.d.Platform.Users().Ensure(ctx, p, api.Profile{Name: strings.TrimSpace(sval.String(in, "name")), Email: strings.TrimSpace(sval.String(in, "email"))})
	f.audit(ctx, c, "rookery.users.ensure", p, nil, err)
	if errors.Is(err, api.ErrInvalid) {
		return nil, invalid("%s is not a person's principal", p)
	}
	if err != nil {
		return nil, err
	}
	return f.userOut(u), nil
}

func (f *usersFacet) setDisabled(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	if err := needAdmin(c); err != nil {
		return nil, err
	}
	in, err := f.input(call, "SetDisabled")
	if err != nil {
		return nil, err
	}
	id, ok := uuidIn(in["id"])
	if !ok {
		return nil, invalid("a person's id is a UUID")
	}
	disabled := in["disabled"] == true
	u, err := f.d.Platform.Users().SetDisabled(ctx, id, disabled)
	f.audit(ctx, c, "rookery.users.setDisabled", "user://"+hex.EncodeToString(id[:]), api.Values{"disabled": disabled}, err)
	if err != nil {
		return nil, f.notFound("person", id, err)
	}
	return f.userOut(u), nil
}

func (f *usersFacet) groups(ctx context.Context, _ *session.ServerCall, _ caller) (any, error) {
	gs, err := f.d.Platform.Users().Groups(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]any, len(gs))
	for i, g := range gs {
		out[i] = f.groupOut(g)
	}
	return out, nil
}

func (f *usersFacet) createGroup(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	if err := needAdmin(c); err != nil {
		return nil, err
	}
	in, err := f.input(call, "CreateGroup")
	if err != nil {
		return nil, err
	}
	name := sval.String(in, "name")
	g, err := f.d.Platform.Users().CreateGroup(ctx, name, sval.String(in, "description"))
	f.audit(ctx, c, "rookery.users.createGroup", "group:"+name, nil, err)
	if err != nil {
		return nil, err
	}
	return f.groupOut(g), nil
}

func (f *usersFacet) deleteGroup(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	if err := needAdmin(c); err != nil {
		return nil, err
	}
	id, err := f.idInput(call, "group")
	if err != nil {
		return nil, err
	}
	err = f.d.Platform.Users().DeleteGroup(ctx, id)
	f.audit(ctx, c, "rookery.users.deleteGroup", "group://"+hex.EncodeToString(id[:]), nil, err)
	return nil, err
}

func (f *usersFacet) membership(call *session.ServerCall) (group, user [16]byte, err error) {
	in, err := f.input(call, "Membership")
	if err != nil {
		return group, user, err
	}
	g, ok1 := uuidIn(in["group"])
	u, ok2 := uuidIn(in["user"])
	if !ok1 || !ok2 {
		return g, u, invalid("a membership names a group and a person by id")
	}
	return g, u, nil
}

func (f *usersFacet) addMember(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	if err := needAdmin(c); err != nil {
		return nil, err
	}
	g, u, err := f.membership(call)
	if err != nil {
		return nil, err
	}
	err = f.d.Platform.Users().AddMember(ctx, g, u)
	f.audit(ctx, c, "rookery.users.addMember", "group://"+hex.EncodeToString(g[:]), api.Values{"user": api.UUID(u)}, err)
	return nil, err
}

func (f *usersFacet) removeMember(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	if err := needAdmin(c); err != nil {
		return nil, err
	}
	g, u, err := f.membership(call)
	if err != nil {
		return nil, err
	}
	err = f.d.Platform.Users().RemoveMember(ctx, g, u)
	f.audit(ctx, c, "rookery.users.removeMember", "group://"+hex.EncodeToString(g[:]), api.Values{"user": api.UUID(u)}, err)
	return nil, err
}

func (f *usersFacet) members(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	id, err := f.idInput(call, "group")
	if err != nil {
		return nil, err
	}
	us, err := f.d.Platform.Users().Members(ctx, id)
	if err != nil {
		return nil, f.notFound("group", id, err)
	}
	return f.usersOutFor(c, us), nil
}
