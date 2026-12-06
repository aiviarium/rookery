package cli

import (
	"reflect"
	"testing"
)

func TestTakeFlag(t *testing.T) {
	rest, v, ok, err := takeFlag([]string{"screenshot", "--out", "a.png", "--grid", "100"}, "--out", "--output")
	if err != nil || !ok || v != "a.png" || !reflect.DeepEqual(rest, []string{"screenshot", "--grid", "100"}) {
		t.Errorf("%v %q %v %v", rest, v, ok, err)
	}
	if rest, _, ok, _ = takeFlag([]string{"click", "1", "2"}, "--out"); ok || len(rest) != 3 {
		t.Errorf("%v %v", rest, ok)
	}
	if _, _, _, err = takeFlag([]string{"screenshot", "--out"}, "--out"); err == nil {
		t.Error("a flag without a value was accepted")
	}
}
