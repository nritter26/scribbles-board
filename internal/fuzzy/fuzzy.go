// Package fuzzy implements a small subsequence matcher used by the command
// palette and title search.
package fuzzy

import (
	"sort"
	"strings"
	"unicode"
)

// Match reports whether pattern is a case-insensitive subsequence of s and
// returns a score (higher is better, 0 means no match).
func Match(pattern, s string) (int, bool) {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return 1, true
	}
	p := []rune(strings.ToLower(pattern))
	t := []rune(strings.ToLower(s))
	pi := 0
	score := 0
	lastMatch := -2
	run := 0
	for ti := 0; ti < len(t) && pi < len(p); ti++ {
		if t[ti] == p[pi] {
			score += 10
			if ti == 0 {
				score += 15
			} else if !isWordSep(t[ti-1]) {
				if ti == lastMatch+1 {
					run++
					score += 8 * run
				}
			} else {
				score += 12
				run = 1
			}
			lastMatch = ti
			pi++
		}
	}
	if pi != len(p) {
		return 0, false
	}
	// Prefer shorter targets.
	score -= len(t) / 4
	return score, true
}

func isWordSep(r rune) bool {
	return unicode.IsSpace(r) || r == '-' || r == '_' || r == '/' || r == '.'
}

// Result pairs an index with a score.
type Result struct {
	Index int
	Score int
}

// Rank scores every candidate against pattern and returns matches sorted by
// score descending (then by original index).
func Rank(pattern string, candidates []string) []Result {
	var out []Result
	for i, c := range candidates {
		if score, ok := Match(pattern, c); ok {
			out = append(out, Result{Index: i, Score: score})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score == out[j].Score {
			return out[i].Index < out[j].Index
		}
		return out[i].Score > out[j].Score
	})
	return out
}
