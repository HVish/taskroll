// Package order makes the keys that a list is kept in the order of. A key is
// text that sorts between two others, so moving an item changes only its own.
package order

import (
	"fmt"
	"strings"
)

// A key is a number of width digits and, where something was put between two
// neighbours, more digits after it, as after a decimal point. Those never end
// in 0, so two keys that differ are two different numbers.
const (
	width  = 9
	middle = 500_000_000 // room for as many before the first as after it
	most   = 1_000_000_000

	// Max is the longest key. Each item put at the same spot takes up to a
	// third of a digit, so a list is spread out again after some 180 of them.
	Max = 64
)

// Nth is the key of the nth of a list that is given new ones.
func Nth(n int) string { return fmt.Sprintf("%0*d", width, middle+n) }

// Valid reports whether s is a key.
func Valid(s string) bool {
	return len(s) >= width && len(s) <= Max && strings.Trim(s, "0123456789") == "" && (len(s) == width || s[len(s)-1] != '0')
}

// Between returns a key after a and before b; an empty one is no neighbour.
// It reports false when there is no room, or the two are not in order: the
// list then needs new keys.
func Between(a, b string) (string, bool) {
	switch {
	case a == "" && b == "":
		return Nth(0), true
	case b == "":
		if n := number(a) + 1; n < most {
			return fmt.Sprintf("%0*d", width, n), true
		}
		return "", false
	case a == "":
		if n := number(b) - 1; n > 0 {
			return fmt.Sprintf("%0*d", width, n), true
		}
		return "", false
	case a >= b:
		return "", false
	}
	// Half the sum of the two, digit by digit, one place further than they go.
	places := max(len(a), len(b)) + 1
	sum := make([]int, places)
	carry := 0
	for i := places - 1; i >= 0; i-- {
		n := digit(a, i) + digit(b, i) + carry
		sum[i], carry = n%10, n/10
	}
	half := make([]byte, places)
	for i, n := range sum {
		n += carry * 10
		half[i], carry = byte('0'+n/2), n%2
	}
	// No more digits than it takes to lie between them.
	for n := width; n <= places; n++ {
		if key := string(half[:n]); key > a && key < b && Valid(key) {
			return key, true
		}
	}
	return "", false
}

// number is a key's first digits.
func number(key string) (n int) {
	for i := range width {
		n = n*10 + digit(key, i)
	}
	return n
}

func digit(key string, i int) int {
	if i >= len(key) {
		return 0
	}
	return int(key[i] - '0')
}
