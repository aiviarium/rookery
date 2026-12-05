package seed_test

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/aiviarium/rookery/rookery/machine/seed"
)

func TestUserData(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	ud, err := seed.UserData(seed.Options{BinaryURL: "https://downloads.example/rookery-linux-amd64", SHA256: sum, Invite: "rk1.invite-token", Name: "cloud-1"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ud, "#cloud-config\n") {
		t.Fatal("no #cloud-config")
	}
	var doc struct {
		Hostname   string `yaml:"hostname"`
		WriteFiles []struct {
			Path, Permissions, Content string
		} `yaml:"write_files"`
		Runcmd [][]string `yaml:"runcmd"`
	}
	if err := yaml.Unmarshal([]byte(ud), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Hostname != "cloud-1" || len(doc.WriteFiles) != 1 || doc.WriteFiles[0].Content != "rk1.invite-token" || doc.WriteFiles[0].Permissions != "0600" {
		t.Fatalf("%+v", doc)
	}
	if len(doc.Runcmd) != 2 || !strings.Contains(doc.Runcmd[0][2], sum+"  /usr/local/bin/rookery.new") ||
		!strings.Contains(doc.Runcmd[1][2], "rookery host join - --name cloud-1 < /run/rookery/invite") {
		t.Fatalf("runcmd: %q", doc.Runcmd)
	}
	for _, bad := range []seed.Options{
		{BinaryURL: "file:///x", SHA256: sum, Invite: "a", Name: "n"},
		{BinaryURL: "https://x/y", SHA256: "12", Invite: "a", Name: "n"},
		{BinaryURL: "https://x/y", SHA256: sum, Invite: "a b", Name: "n"},
		{BinaryURL: "https://x/y", SHA256: sum, Invite: "a", Name: "-n"},
	} {
		if _, err := seed.UserData(bad); err == nil {
			t.Fatalf("%+v makes a seed", bad)
		}
	}
}

func TestHostUserData(t *testing.T) {
	ud, err := seed.HostUserData("swift-otter", "rk1.invite-token")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ud, "#cloud-config\n") {
		t.Fatal("no #cloud-config")
	}
	var doc struct {
		Hostname string     `yaml:"hostname"`
		Runcmd   [][]string `yaml:"runcmd"`
	}
	if err := yaml.Unmarshal([]byte(ud), &doc); err != nil {
		t.Fatal(err)
	}
	want := "curl -fsSL " + seed.InstallScript + " | sh -s -- host rk1.invite-token"
	if doc.Hostname != "swift-otter" || len(doc.Runcmd) != 1 || len(doc.Runcmd[0]) != 3 || doc.Runcmd[0][2] != want {
		t.Fatalf("%+v", doc)
	}
	for _, bad := range [][2]string{{"-x", "a"}, {"n", ""}, {"n", "a b"}, {"n", "a'b"}, {"n", "a;b"}} {
		if _, err := seed.HostUserData(bad[0], bad[1]); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}

func TestJoinScript(t *testing.T) {
	line, err := seed.JoinScript("rk1.invite-token")
	if err != nil {
		t.Fatal(err)
	}
	if want := "curl -fsSL " + seed.InstallScript + " | sudo sh -s -- host rk1.invite-token"; line != want {
		t.Fatalf("got %q, want %q", line, want)
	}
	for _, bad := range []string{"", "a b", "a'b", "a;b", "a$(b)"} {
		if _, err := seed.JoinScript(bad); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}
