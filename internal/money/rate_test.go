package money

import "testing"

func TestParseRate(t *testing.T) {
	good := map[string]int64{"7.65432": 765432000, "1": 100000000, " 0.5 ": 50000000, "7.12345678": 712345678}
	for in, want := range good {
		if got, err := ParseRate(in); err != nil || got != want {
			t.Errorf("ParseRate(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "0", "0.0", "-1", "+1", "abc", "1.123456789", ".5", "1e3", "1,5", "9999999999"} {
		if _, err := ParseRate(bad); err == nil {
			t.Errorf("ParseRate(%q) should fail", bad)
		}
	}
}

func TestFormatRate(t *testing.T) {
	for in, want := range map[int64]string{765432000: "7.65432", 100000000: "1.00", 50000000: "0.50", 712345678: "7.12345678"} {
		if got := FormatRate(in); got != want {
			t.Errorf("FormatRate(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestConvert(t *testing.T) {
	rate, _ := ParseRate("7.6529")
	// 100.00 USD → 765.29 GTQ
	if got := Convert(10000, 2, 2, rate, false); got != 76529 {
		t.Errorf("forward = %d", got)
	}
	// 765.29 GTQ → 100.00 USD using the same USD→GTQ rate inverted
	if got := Convert(76529, 2, 2, rate, true); got != 10000 {
		t.Errorf("inverse = %d", got)
	}
	// rounds half up: 0.01 USD * 7.5 = 0.075 → 0.08 (8 minor)
	r75, _ := ParseRate("7.5")
	if got := Convert(1, 2, 2, r75, false); got != 8 {
		t.Errorf("half up = %d", got)
	}
	// different decimals: 1000 JPY (0 decimals) at 0.05 USD → 50.00 USD
	r, _ := ParseRate("0.05")
	if got := Convert(1000, 0, 2, r, false); got != 5000 {
		t.Errorf("0→2 decimals = %d", got)
	}
	// huge amounts don't overflow int64 in the intermediate product
	big, _ := ParseRate("999999")
	if got := Convert(1_000_000_000_000, 2, 2, big, false); got != 999_999_000_000_000_000 {
		t.Errorf("big = %d", got)
	}
}
