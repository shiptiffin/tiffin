package email

import "testing"

func TestHideAddresses(t *testing.T) {
	in := `550 5.1.1 <jane.doe@gmail.com>: user unknown; "ann@example.org" too`
	want := `550 5.1.1 <…@gmail.com>: user unknown; "…@example.org" too`
	if got := hideAddresses(in); got != want {
		t.Errorf("%s", got)
	}
}
