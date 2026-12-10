package utils

import "testing"

func TestSupportsHyperlinksRex(t *testing.T) {
	if !SupportsHyperlinks([]string{"TERM_PROGRAM=rex"}) {
		t.Error("expected Rex to support hyperlinks")
	}
}
