package audio

import "testing"

func TestPronounce(t *testing.T) {
	cases := map[string]string{
		"Chơi miễn phí tại 5row.online": "Chơi miễn phí tại five row chấm online",
		"Comment 5row để vào chơi!":     "Comment five row để vào chơi!",
		"Thách đấu tại 5Row.online nhé": "Thách đấu tại five row chấm online nhé",
		"đánh H8":                       "đánh H8",
	}
	for in, want := range cases {
		if got := Pronounce(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}
