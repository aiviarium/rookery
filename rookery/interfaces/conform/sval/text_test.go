package sval_test

import (
	"testing"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

func TestTextReplacesWhatIsNotUTF8(t *testing.T) {
	if got := sval.Text([]byte("ok \xff\xfe done")); got != "ok � done" {
		t.Fatalf("text = %q", got)
	}
	if got := sval.Text(nil); got != "" {
		t.Fatalf("empty = %q", got)
	}
}
