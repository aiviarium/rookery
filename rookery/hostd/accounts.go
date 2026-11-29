package hostd

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"syscall"
)

// Account is a system account programs run as.
type Account struct {
	Name  string
	UID   uint32
	GID   uint32
	Home  string
	Shell string
}

// errNoAccount is a precondition: the account is not on this host.
type errNoAccount struct{ name, role string }

func (e *errNoAccount) Error() string {
	if e.role != "" && e.role != e.name {
		return fmt.Sprintf("this host has no %s account (%s); apply its profile, or set %s in rookeryd.json", e.role, e.name, e.role)
	}
	return fmt.Sprintf("this host has no account %s", e.name)
}

// lookupAccount reads an account from the system's user database.
func lookupAccount(name string) (*Account, error) {
	if name == "" {
		return nil, &errNoAccount{name: name}
	}
	u, err := user.Lookup(name)
	if err != nil {
		return nil, &errNoAccount{name: name}
	}
	uid, _ := strconv.ParseUint(u.Uid, 10, 32)
	gid, _ := strconv.ParseUint(u.Gid, 10, 32)
	return &Account{Name: u.Username, UID: uint32(uid), GID: uint32(gid), Home: u.HomeDir, Shell: shellOf(u.Username)}, nil
}

// shellOf reads an account's login shell from /etc/passwd, which os/user
// does not give.
func shellOf(name string) string {
	f, err := os.Open("/etc/passwd")
	if err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			p := strings.Split(sc.Text(), ":")
			if len(p) >= 7 && p[0] == name && p[6] != "" {
				return p[6]
			}
		}
	}
	if _, err := os.Stat("/bin/bash"); err == nil {
		return "/bin/bash"
	}
	return "/bin/sh"
}

// accountByUID finds the name of an account by its uid, or the number.
func accountByUID(uid uint32) string {
	u, err := user.LookupId(strconv.FormatUint(uint64(uid), 10))
	if err != nil {
		return strconv.FormatUint(uint64(uid), 10)
	}
	return u.Username
}

// self is the account rookeryd runs as.
func self() *Account {
	uid := uint32(os.Getuid())
	a, err := lookupAccount(accountByUID(uid))
	if err != nil {
		home, _ := os.UserHomeDir()
		return &Account{Name: strconv.FormatUint(uint64(uid), 10), UID: uid, GID: uint32(os.Getgid()), Home: home, Shell: "/bin/sh"}
	}
	return a
}

// resolve maps an account as callers name it (agent, operator, root, or
// the name of the agent or the operator) to a system account.
func (d *Daemon) resolve(name string) (*Account, error) {
	s := d.settings()
	role := name
	switch name {
	case "", "agent", s.Agent:
		name, role = s.Agent, "agent"
	case "operator", s.Operator:
		if s.Operator == "" {
			return nil, &errNoAccount{name: "operator", role: "operator"}
		}
		name, role = s.Operator, "operator"
	case "root":
	default:
		return nil, fmt.Errorf("%w: an account is agent, operator or root, not %q", errInvalid, name)
	}
	if d.layout.Single {
		a := *self()
		if d.layout.Home != "" {
			a.Home = d.layout.Home
			if err := os.MkdirAll(a.Home, 0o700); err != nil {
				return nil, err
			}
		}
		return &a, nil
	}
	a, err := lookupAccount(name)
	if err != nil {
		return nil, &errNoAccount{name: name, role: role}
	}
	return a, nil
}

// command builds a program to run as an account: a clean environment of
// its own, its home as the folder unless cwd is given, and its uid and
// groups when that is not rookeryd's own. A program run as the agent goes
// through the agent's wrapper when there is one.
func (d *Daemon) command(a *Account, role string, argv []string, cwd string, env map[string]string) (*exec.Cmd, error) {
	if len(argv) == 0 {
		argv = []string{a.Shell, "-l"}
	}
	if role == "agent" && !d.layout.Single {
		if w := d.settings().AgentEnv; w != "" {
			if _, err := os.Stat(w); err == nil {
				argv = append([]string{w}, argv...)
			}
		}
	}
	c := exec.Command(argv[0], argv[1:]...)
	lang := os.Getenv("LANG")
	if lang == "" {
		lang = "C.UTF-8"
	}
	c.Env = []string{"HOME=" + a.Home, "USER=" + a.Name, "LOGNAME=" + a.Name, "SHELL=" + a.Shell,
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "LANG=" + lang}
	for k, v := range env {
		if k == "" || strings.ContainsAny(k, "=\x00") || strings.ContainsRune(v, 0) {
			return nil, fmt.Errorf("%w: the variable %q", errInvalid, k)
		}
		c.Env = append(c.Env, k+"="+v)
	}
	c.Dir = a.Home
	if cwd != "" {
		c.Dir = cwd
	}
	if st, err := os.Stat(c.Dir); err != nil || !st.IsDir() {
		c.Dir = "/"
		if cwd != "" {
			return nil, fmt.Errorf("%w: no folder %s", errInvalid, cwd)
		}
	}
	c.SysProcAttr = &syscall.SysProcAttr{}
	if a.UID != uint32(os.Getuid()) {
		c.SysProcAttr.Credential = &syscall.Credential{Uid: a.UID, Gid: a.GID, Groups: groupsOf(a)}
	}
	return c, nil
}

// groupsOf lists an account's supplementary groups.
func groupsOf(a *Account) []uint32 {
	u, err := user.Lookup(a.Name)
	if err != nil {
		return []uint32{a.GID}
	}
	ids, err := u.GroupIds()
	if err != nil {
		return []uint32{a.GID}
	}
	var out []uint32
	for _, g := range ids {
		if n, err := strconv.ParseUint(g, 10, 32); err == nil {
			out = append(out, uint32(n))
		}
	}
	return out
}
