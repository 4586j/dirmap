package backend

import (
	"testing"
)

func TestParseLast(t *testing.T) {
	cases := []struct {
		in   string
		want int64
	}{
		{"", 86400},
		{"45s", 45},
		{"30m", 1800},
		{"2h", 7200},
		{"7d", 7 * 86400},
		{"1h30m", 5400},
	}
	for _, c := range cases {
		got, err := parseLast(c.in)
		if err != nil || got != c.want {
			t.Errorf("parseLast(%q) = (%d, %v), want (%d, nil)", c.in, got, err, c.want)
		}
	}

	bad := []string{"10w", "abc", "x"}
	for _, b := range bad {
		if _, err := parseLast(b); err == nil {
			t.Errorf("parseLast(%q) 应报错", b)
		}
	}
}

func TestDiskTopRejectsInvalidBy(t *testing.T) {
	if _, err := DiskTop("invalid", "24h", "", 10, false); err == nil {
		t.Fatal("非法 by 参数应被白名单拒绝")
	}
}
