package main

import "testing"

func TestUpdateKey(t *testing.T) {
	for in, want := range map[string]string{oldUpdateKey: defaultUpdateKey, " " + oldUpdateKey + "\n": defaultUpdateKey, defaultUpdateKey: defaultUpdateKey, "somebody else's": "somebody else's"} {
		if got := updateKey(&Config{UpdatePubKey: in}); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
