package audio

import (
	"regexp"
	"strings"
	"unicode"
)

const maxNameRunes = 20

var (
	urlRe     = regexp.MustCompile(`(?i)(https?://\S+|www\.\S+|\S+\.(com|net|org|vn|online|io|me|link|xyz|shop|top)(/\S*)?)`)
	leetInner = map[rune]rune{'0': 'o', '1': 'i', '3': 'e', '4': 'a', '5': 's', '7': 't', '@': 'a', '$': 's'}
)

// SanitizeName turns a TikTok display name into something a small Vietnamese
// TTS can read: URLs, emoji and symbols are dropped, separators become
// spaces, digits/@/$ inside a word are read as letters ("h4ck3r" -> "hacker"),
// long digit runs and non-Latin scripts are dropped, runs of 3+ equal letters
// shrink to one, and the result is cut to ~20 runes on a word boundary.
// ok=false means "say the generic clip instead": nothing pronounceable is
// left, or the name (raw or cleaned) hits the bad-word list.
func SanitizeName(raw string, bad []string) (string, bool) {
	if HasBadWord(raw, bad) {
		return "", false
	}
	s := urlRe.ReplaceAllString(raw, " ")
	rs := []rune(s)
	var b strings.Builder
	for i, r := range rs {
		switch {
		case unicode.IsLetter(r) && unicode.In(r, unicode.Latin):
			b.WriteRune(r)
		case unicode.IsDigit(r) && r < 128, r == '@' || r == '$':
			if l, ok := leetInner[r]; ok && i > 0 && i < len(rs)-1 && isLatinLetter(rs[i-1]) && isLatinLetter(rs[i+1]) {
				b.WriteRune(l)
			} else if unicode.IsDigit(r) {
				// a digit next to letters starts its own word: "minh2005" -> "minh 2005"
				if i > 0 && isLatinLetter(rs[i-1]) {
					b.WriteRune(' ')
				}
				b.WriteRune(r)
				if i < len(rs)-1 && isLatinLetter(rs[i+1]) {
					b.WriteRune(' ')
				}
			} else {
				b.WriteRune(' ')
			}
		case unicode.IsMark(r):
			b.WriteRune(r) // combining Vietnamese tone marks (NFD input)
		default:
			b.WriteRune(' ') // emoji, symbols, punctuation, other scripts
		}
	}
	var words []string
	letters, vowels := 0, 0
	for _, w := range strings.Fields(b.String()) {
		if isDigits(w) && len(w) > 4 {
			continue // "user8836281": skip the number, keep the word
		}
		w = squeeze(w)
		for _, r := range w {
			if isLatinLetter(r) {
				letters++
				if isVowel(r) {
					vowels++
				}
			}
		}
		words = append(words, w)
	}
	if letters < 2 || vowels == 0 {
		return "", false
	}
	if letters >= 5 && vowels*5 < letters { // "xxzqrtk": no way to read it
		return "", false
	}
	out := ""
	for _, w := range words {
		next := w
		if out != "" {
			next = out + " " + w
		}
		if len([]rune(next)) > maxNameRunes {
			if out == "" { // a single long word: hard cut
				out = string([]rune(w)[:maxNameRunes])
			}
			break
		}
		out = next
	}
	if HasBadWord(out, bad) || HasBadWord(strings.ReplaceAll(out, " ", ""), bad) {
		return "", false
	}
	return out, true
}

func isLatinLetter(r rune) bool { return unicode.IsLetter(r) && unicode.In(r, unicode.Latin) }

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// squeeze shrinks runs of 3+ equal letters to one ("Hoaaaa" -> "Hoa").
func squeeze(w string) string {
	rs := []rune(w)
	var out []rune
	for i := 0; i < len(rs); {
		j := i
		for j < len(rs) && unicode.ToLower(rs[j]) == unicode.ToLower(rs[i]) {
			j++
		}
		if j-i >= 3 && unicode.IsLetter(rs[i]) {
			out = append(out, rs[i])
		} else {
			out = append(out, rs[i:j]...)
		}
		i = j
	}
	return string(out)
}

// isVowel: Latin vowels including Vietnamese ones with any diacritic, and y.
func isVowel(r rune) bool {
	r = unicode.ToLower(r)
	if strings.ContainsRune("aeiouy", r) {
		return true
	}
	return strings.ContainsRune("àáảãạăằắẳẵặâầấẩẫậèéẻẽẹêềếểễệìíỉĩịòóỏõọôồốổỗộơờớởỡợùúủũụưừứửữựỳýỷỹỵ", r)
}
