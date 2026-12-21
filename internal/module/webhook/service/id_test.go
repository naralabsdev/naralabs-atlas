package service

import "testing"

func TestValidIDAcceptsOnlyCanonicalUUIDs(t *testing.T) {
	cases := map[string]bool{
		"8e8a354e-242b-47b4-ba6f-cb592954e804":  true,
		"8E8A354E-242B-47B4-BA6F-CB592954E804":  true,
		"{id}":                                  false,
		"":                                      false,
		"not-a-uuid":                            false,
		"8e8a354e242b47b4ba6fcb592954e804":      false,
		"8e8a354e-242b-47b4-ba6f-cb592954e80":   false,
		"8e8a354e-242b-47b4-ba6f-cb592954e804 ": false,
	}
	for id, want := range cases {
		if got := validID(id); got != want {
			t.Errorf("validID(%q) = %v, want %v", id, got, want)
		}
	}
}
