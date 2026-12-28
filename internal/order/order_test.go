package order

import (
	"math/rand/v2"
	"slices"
	"testing"
)

func TestBetween(t *testing.T) {
	for _, c := range []struct{ a, b, want string }{
		{"", "", "500000000"},
		{"500000000", "", "500000001"},
		{"5000000005", "", "500000001"},
		{"", "500000000", "499999999"},
		{"", "5000000005", "499999999"},
		{"500000000", "500000001", "5000000005"},
		{"500000000", "5000000005", "5000000002"},
		{"500000000", "5000000001", "50000000005"},
		{"500000000", "500000010", "500000005"},
	} {
		if got, ok := Between(c.a, c.b); !ok || got != c.want {
			t.Errorf("between %q and %q: %q %v, not %q", c.a, c.b, got, ok, c.want)
		}
	}
	for _, c := range [][2]string{{"5", "5"}, {"500000001", "500000000"}, {"500000000", "500000000"}, {"999999999", ""}, {"", "000000001"}} {
		if got, ok := Between(c[0], c[1]); ok {
			t.Errorf("between %v: %q", c, got)
		}
	}
}

// Wherever they are put, keys stay apart, in order and within the length, and
// a list seldom needs new ones.
func TestBetweenAnywhere(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for name, at := range map[string]func(n int) int{
		"first":       func(int) int { return 0 },
		"last":        func(n int) int { return n },
		"after one":   func(n int) int { return min(n, 1) },
		"before one":  func(n int) int { return max(0, n-1) },
		"in the half": func(n int) int { return n / 2 },
		"anywhere":    func(n int) int { return r.IntN(n + 1) },
	} {
		var keys []string
		renewed := 0
		for range 10_000 {
			i := at(len(keys))
			key, ok := Between(edge(keys, i-1), edge(keys, i))
			if !ok {
				renewed++
				for j := range keys {
					keys[j] = Nth(j)
				}
				key, ok = Between(edge(keys, i-1), edge(keys, i))
			}
			if !ok || !Valid(key) {
				t.Fatalf("%s: %q", name, key)
			}
			keys = slices.Insert(keys, i, key)
		}
		if !slices.IsSorted(keys) || len(slices.Compact(slices.Clone(keys))) != len(keys) {
			t.Errorf("%s: not in order", name)
		}
		if renewed > 80 {
			t.Errorf("%s: %d times new keys", name, renewed)
		}
	}
}

func edge(keys []string, i int) string {
	if i < 0 || i == len(keys) {
		return ""
	}
	return keys[i]
}
