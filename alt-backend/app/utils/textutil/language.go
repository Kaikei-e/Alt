package textutil

import (
	"strings"
	"unicode"
)

// DetectLanguage returns "ja", "en" or "und" by the same rule as pre-processor (ADR-000776).
func DetectLanguage(text string) string {
	if strings.TrimSpace(text) == "" {
		return "und"
	}

	var jpLetters, enLetters int
	for _, r := range text {
		switch {
		case isJapaneseLetter(r):
			jpLetters++
		case unicode.IsLetter(r) && r < 0x0100:
			enLetters++
		}
	}

	totalLetters := jpLetters + enLetters
	if totalLetters < 2 {
		return "und"
	}

	// A minority of CJK letters is already a strong sign, because each one carries a whole word or syllable.
	if jpLetters*3 >= totalLetters {
		return "ja"
	}
	if enLetters > jpLetters {
		return "en"
	}
	return "und"
}

func isJapaneseLetter(r rune) bool {
	switch {
	case unicode.Is(unicode.Hiragana, r):
		return true
	case unicode.Is(unicode.Katakana, r):
		return true
	case unicode.Is(unicode.Han, r):
		return true
	}
	return false
}
