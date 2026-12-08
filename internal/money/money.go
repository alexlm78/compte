// Package money handles amounts as integer minor units (cents).
package money

import (
	"fmt"
	"strconv"
	"strings"
)

// Parse converts "12.34" into 1234 given the currency's decimal places.
func Parse(s string, minorUnit int) (int64, error) {
	s = strings.TrimSpace(s)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	whole, frac, _ := strings.Cut(s, ".")
	if whole == "" || len(frac) > minorUnit {
		return 0, fmt.Errorf("invalid amount %q", s)
	}
	frac += strings.Repeat("0", minorUnit-len(frac))
	v, err := strconv.ParseInt(whole+frac, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid amount %q", s)
	}
	if neg {
		v = -v
	}
	return v, nil
}

// Format converts 1234 into "12.34".
func Format(minor int64, minorUnit int) string {
	sign := ""
	if minor < 0 {
		sign, minor = "-", -minor
	}
	if minorUnit == 0 {
		return sign + strconv.FormatInt(minor, 10)
	}
	p := int64(1)
	for i := 0; i < minorUnit; i++ {
		p *= 10
	}
	return fmt.Sprintf("%s%d.%0*d", sign, minor/p, minorUnit, minor%p)
}
