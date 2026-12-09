package money

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

// RateScale: exchange rates are stored as integers scaled by 1e8 (never floats).
const (
	RateScale    = 100_000_000
	rateDecimals = 8
	maxRateE8    = 1_000_000 * RateScale // rates above 1,000,000 are almost surely typos
)

// ParseRate converts "7.65432" into 765432000 (units of "to" per 1 "from", × 1e8).
func ParseRate(s string) (int64, error) {
	s = strings.TrimSpace(s)
	whole, frac, _ := strings.Cut(s, ".")
	if whole == "" || len(frac) > rateDecimals || !digits(whole) || !digits(frac) {
		return 0, fmt.Errorf("invalid rate %q (max %d decimals)", s, rateDecimals)
	}
	frac += strings.Repeat("0", rateDecimals-len(frac))
	v, err := strconv.ParseInt(whole+frac, 10, 64)
	if err != nil || v <= 0 || v > maxRateE8 {
		return 0, fmt.Errorf("invalid rate %q", s)
	}
	return v, nil
}

func digits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// FormatRate converts 765432000 into "7.65432" (trailing zeros trimmed, at least 2 decimals).
func FormatRate(e8 int64) string {
	s := fmt.Sprintf("%d.%08d", e8/RateScale, e8%RateScale)
	s = strings.TrimRight(s, "0")
	if i := strings.IndexByte(s, '.'); len(s)-i-1 < 2 {
		s += strings.Repeat("0", 2-(len(s)-i-1))
	}
	return s
}

// Convert turns an amount in minor units of one currency into minor units of
// another. rateE8 is "to per from"; with inverse the rate is applied the other
// way (to = from / rate). Rounds half up. big.Int avoids int64 overflow.
func Convert(fromMinor int64, fromUnit, toUnit int, rateE8 int64, inverse bool) int64 {
	num := big.NewInt(fromMinor)
	num.Mul(num, pow10(toUnit))
	den := pow10(fromUnit)
	scale, rate := big.NewInt(RateScale), big.NewInt(rateE8)
	if inverse {
		num.Mul(num, scale)
		den.Mul(den, rate)
	} else {
		num.Mul(num, rate)
		den.Mul(den, scale)
	}
	// round half up: (2*num + den) / (2*den)
	num.Lsh(num, 1)
	num.Add(num, den)
	den.Lsh(den, 1)
	return num.Quo(num, den).Int64()
}

func pow10(n int) *big.Int {
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(n)), nil)
}
