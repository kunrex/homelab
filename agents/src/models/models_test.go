package models

import "testing"

func TestCapabilitiesValid(t *testing.T) {
	for c := Capabilities(0); c < 8; c++ {
		if !c.Valid() {
			t.Fatalf("rejected defined flags %d", c)
		}
	}
	for _, c := range []Capabilities{8, 9, 1 << 31, ^Capabilities(0)} {
		if c.Valid() {
			t.Fatalf("accepted undefined flags %d", c)
		}
	}
}
