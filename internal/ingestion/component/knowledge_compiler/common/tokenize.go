package common

// EstimateTokens is a lightweight, dependency-free token estimate used when no
// real Tokenizer is injected. ASCII text is counted at ~4 chars/token; non-ASCII
// runes (CJK, full-width punctuation, Roman numerals) are counted one token per
// rune because dividing UTF-8 byte length by four underestimates them badly.
func EstimateTokens(s string) int {
	if s == "" {
		return 0
	}
	ascii, other := 0, 0
	for _, r := range s {
		if r < 0x80 {
			ascii++
		} else {
			other++
		}
	}
	n := (ascii+3)/4 + other
	if n == 0 {
		return 1
	}
	return n
}

// numTokens returns the token count of s using tok when non-nil, else EstimateTokens.
func numTokens(tok Tokenizer, s string) int {
	if tok != nil {
		return tok.NumTokens(s)
	}
	return EstimateTokens(s)
}
