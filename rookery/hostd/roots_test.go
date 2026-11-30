//go:build linux

package hostd

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseMounts(t *testing.T) {
	in := `22 1 0:21 / /proc rw,nosuid shared:5 - proc proc rw
25 1 8:2 / / rw,relatime shared:1 - ext4 /dev/sda2 rw
30 25 8:17 / /mnt/my\040data rw,relatime shared:9 - xfs /dev/sdb1 rw
31 25 0:40 /etc/hosts /etc/hosts rw - ext4 /dev/sda2 rw
garbage
`
	got := parseMounts(strings.NewReader(in))
	want := []mount{{"/proc", "proc", "proc"}, {"/", "ext4", "/dev/sda2"}, {"/mnt/my data", "xfs", "/dev/sdb1"}, {"/etc/hosts", "ext4", "/dev/sda2"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mounts: %+v", got)
	}
}

func TestListRoots(t *testing.T) {
	dirs := map[string]bool{"/home/ada": true, "/home/agent": true, "/mnt/my data": true, "/srv": true, "/run/user/1000": true}
	isDir := func(p string) bool { return dirs[p] }
	mounts := []mount{
		{"/", "ext4", "/dev/sda2"},
		{"/proc", "proc", "proc"},
		{"/srv", "ext4", "/dev/sdc1"},
		{"/mnt/my data", "xfs", "/dev/sdb1"},
		{"/etc/hosts", "ext4", "/dev/sda2"}, // a file, bound in by Docker
		{"/run/user/1000", "ext4", "/dev/sda2"},
		{"/home/agent", "ext4", "/dev/sda2"},
	}
	agent := root{"/home/agent", true, "The agent's home"}
	got := listRoots("/", agent, []string{"/home/notadir", "/home/agent", "/home/ada"}, mounts, isDir, false)
	want := []root{
		{"/home/agent", true, "The agent's home"},
		{"/", false, "The whole system"},
		{"/home/ada", false, "Home of ada"},
		{"/mnt/my data", false, "xfs from /dev/sdb1"},
		{"/srv", false, "ext4 from /dev/sdc1"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("roots:\n%+v\nwant\n%+v", got, want)
	}
	// A browse folder other than / keeps to what is inside it.
	got = listRoots("/srv", root{}, nil, mounts, isDir, false)
	if !reflect.DeepEqual(got, []root{{"/srv", false, "The whole system"}}) {
		t.Fatalf("roots inside /srv: %+v", got)
	}
	// Root may write everywhere.
	got = listRoots("/", root{}, []string{"/home/ada"}, mounts, isDir, true)
	want = []root{
		{"/", true, "The whole system"},
		{"/home/ada", true, "Home of ada"},
		{"/home/agent", true, "ext4 from /dev/sda2"},
		{"/mnt/my data", true, "xfs from /dev/sdb1"},
		{"/srv", true, "ext4 from /dev/sdc1"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("root's roots:\n%+v\nwant\n%+v", got, want)
	}
}

func TestPeopleAccounts(t *testing.T) {
	f := filepath.Join(t.TempDir(), "passwd")
	in := "root:x:0:0:root:/root:/bin/bash\nwww-data:x:33:33::/var/www:/usr/sbin/nologin\n" +
		"zoe:x:1001:1001::/home/zoe:/bin/bash\nada:x:1000:1000::/home/ada:/bin/bash\nnobody:x:65534:65534::/nonexistent:/usr/sbin/nologin\nbad line\n"
	if err := os.WriteFile(f, []byte(in), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := peopleAccounts(f); !reflect.DeepEqual(got, []string{"ada", "zoe"}) {
		t.Fatalf("people: %v", got)
	}
}
