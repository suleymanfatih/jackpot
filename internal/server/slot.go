package server

import (
	"crypto/rand"
	"math/big"
)

// Symbols are short so they render nicely in terminals.
var symbols = []string{"CHERRY", "LEMON", "BAR", "SEVEN", "STAR"}

// Weighted distribution (higher = more common). Tweak to adjust feel / RTP.
var weights = []int{30, 30, 20, 8, 12}

func spinSymbols() []string {
	out := make([]string, 3)
	for i := 0; i < 3; i++ {
		out[i] = pickWeighted(symbols, weights)
	}
	return out
}

func payoutFor(s []string) int {
	if len(s) != 3 {
		return 0
	}
	// 3 of a kind
	if s[0] == s[1] && s[1] == s[2] {
		switch s[0] {
		case "SEVEN":
			return 200
		case "STAR":
			return 120
		case "BAR":
			return 60
		case "CHERRY":
			return 40
		case "LEMON":
			return 30
		}
	}
	// 2 of a kind (small)
	if s[0] == s[1] || s[1] == s[2] {
		return 12
	}
	return 0
}

func pickWeighted(items []string, w []int) string {
	total := 0
	for _, x := range w {
		total += x
	}
	n, _ := rand.Int(rand.Reader, big.NewInt(int64(total)))
	v := int(n.Int64())
	acc := 0
	for i, x := range w {
		acc += x
		if v < acc {
			return items[i]
		}
	}
	return items[len(items)-1]
}
