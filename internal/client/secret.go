package client

import (
	"regexp"
	"strings"
	"unicode"
)

var (
	reEmail       = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[A-Za-z]{2,}$`)
	reTokenPrefix = regexp.MustCompile(`^(ghp_|gho_|github_pat_|glpat-|sk-|sk_live_|pk_live_|xox[abpr]-|AKIA|eyJ)`)
	reNumberish   = regexp.MustCompile(`^[0-9 .,:/+\-()]+$`)
)

// LooksLikeSecret guesses whether a copied text could be a password, key or token:
// a single "word" of 8–128 characters that mixes character classes and is not
// a URL, e-mail address, path or plain number.
func LooksLikeSecret(s string) bool {
	s = strings.TrimSpace(s)
	n := len([]rune(s))
	if n < 8 || n > 128 || strings.ContainsFunc(s, unicode.IsSpace) {
		return false
	}
	if reTokenPrefix.MatchString(s) && n >= 16 {
		return true
	}
	low := strings.ToLower(s)
	if strings.Contains(low, "://") || strings.HasPrefix(low, "www.") || reEmail.MatchString(s) ||
		strings.HasPrefix(s, "/") || strings.HasPrefix(s, "~/") || strings.Contains(s, `\`) ||
		reNumberish.MatchString(s) {
		return false
	}
	var lower, upper, digit, symbol bool
	for _, r := range s {
		switch {
		case unicode.IsLower(r):
			lower = true
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsDigit(r):
			digit = true
		case strings.ContainsRune(",.;:'\"-()", r): // ordinary punctuation in words/lists
		default:
			symbol = true
		}
	}
	classes := 0
	for _, b := range []bool{lower, upper, digit, symbol} {
		if b {
			classes++
		}
	}
	if classes >= 3 {
		return true
	}
	// Long random-looking strings (API keys, hex tokens, UUIDs): letters and digits mixed.
	return n >= 20 && digit && (lower || upper)
}

// MaskedTitle returns a display title for an item, hiding possible secrets.
func (it Item) MaskedTitle(max int, mask bool) string {
	if mask && it.Kind == "text" && LooksLikeSecret(it.Text) {
		return "•••••••• (verdeckt)"
	}
	return it.Title(max)
}
