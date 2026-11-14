package textsafe

import "testing"

func TestReading(t *testing.T) {
	for _, c := range sharedVectors(t).Reading {
		if got := Reading(c.source()); got != c.Want {
			t.Errorf("Reading(%q) = %q, want %q", c.source(), got, c.Want)
		}
	}
}
