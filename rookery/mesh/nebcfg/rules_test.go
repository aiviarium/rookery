package nebcfg

import "testing"

func TestRelayRules(t *testing.T) {
	out, err := rules(RelayRules("10.42.1.5"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0]["cidr"] != "10.42.1.5/32" || out[0]["port"] != "80" || out[1]["port"] != "443" || out[0]["group"] != nil {
		t.Fatalf("rules %v", out)
	}
	if _, err := rules([]Rule{{Port: "80", Proto: "tcp", CIDR: "nope"}}, nil); err == nil {
		t.Fatal("a bad cidr was taken")
	}
}
