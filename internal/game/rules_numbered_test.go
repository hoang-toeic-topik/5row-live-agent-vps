package game

import "testing"

func TestParseCellNumbered(t *testing.T) {
	for in, want := range map[string]string{
		"1": "A1", "15": "O1", "16": "A2", "142": "G10", "285": "O19", "#113": "H8", " 7 ": "G1",
		"0": "", "286": "", "H8": "H8", "8 10": ParseCell("8 10"), "hello": "",
	} {
		if got := ParseCellNumbered(in); got != want {
			t.Errorf("ParseCellNumbered(%q) = %q, want %q", in, got, want)
		}
	}
}
