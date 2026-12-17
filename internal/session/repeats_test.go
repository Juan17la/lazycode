package session

import "testing"

func TestRepeats(t *testing.T) {
	got := Repeats([]string{
		"Write table tests for this function and run them",
		"yes, go on",
		"yes, go on",
		"[Request interrupted by user]",
		"[Request interrupted by user]",
		"[Request interrupted by user]",
		"Review the diff for security problems",
		"write table tests for this function, then run them",
		"/review the diff for security problems",
		"Write table tests for the function and run them.",
		"Review this diff for security problems please",
	}, 2)
	want := []Repeat{
		{"Write table tests for the function and run them.", 3},
		{"Review this diff for security problems please", 2},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: got %v, want %v", i, got[i], want[i])
		}
	}
}
