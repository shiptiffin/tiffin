package postgres

import "testing"

func TestScramMatches(t *testing.T) {
	// The exchange in RFC 7677, as Postgres stores it.
	const stored = "SCRAM-SHA-256$4096:W22ZaJ0SNY7soEsUEjb6gQ==$WG5d8oPm3OtcPnkdi4Uo7BkeZkBFzpcXkuLmtbsT4qY=:wfPLwcE6nTWhTAmQ7tl2KeoiWGPlZqQxSrmfPwDl2dU="
	if !scramMatches(stored, "pencil") {
		t.Error("the same password must match, or it is set again with a new salt")
	}
	for _, s := range []string{"", "md5abc", "SCRAM-SHA-256$x:y$z", stored[:40]} {
		if scramMatches(s, "pencil") {
			t.Errorf("%q matched", s)
		}
	}
	if scramMatches(stored, "pencils") {
		t.Error("another password matched")
	}
}
