package game

import "testing"

func TestParseCellReversed(t *testing.T) {
	for in, want := range map[string]string{"10H": "H10", "10 h": "H10", "8-A": "A8", "H10": "H10"} {
		if got := ParseCell(in); got != want {
			t.Errorf("ParseCell(%q)=%q want %q", in, got, want)
		}
	}
}
