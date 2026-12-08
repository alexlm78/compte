package money

import "testing"

func TestRoundTrip(t *testing.T) {
	cases := []struct {
		in   string
		want int64
	}{{"12.34", 1234}, {"0.05", 5}, {"7", 700}, {"-1.5", -150}}
	for _, c := range cases {
		got, err := Parse(c.in, 2)
		if err != nil || got != c.want {
			t.Fatalf("Parse(%q) = %d, %v; want %d", c.in, got, err, c.want)
		}
	}
	if s := Format(-150, 2); s != "-1.50" {
		t.Fatalf("Format = %s", s)
	}
}

func TestParseErrors(t *testing.T) {
	for _, in := range []string{"", "abc", "1.234", "."} {
		if _, err := Parse(in, 2); err == nil {
			t.Fatalf("Parse(%q) expected error", in)
		}
	}
}
