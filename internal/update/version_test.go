package update

import "testing"

func TestIsNewer(t *testing.T) {
	cases := []struct {
		candidate, current string
		want               bool
	}{
		{"0.2.0", "0.1.0", true},
		{"0.1.0", "0.1.0", false},
		{"0.0.9", "0.1.0", false},
		{"v0.2.0", "0.1.0", true},                          // tag prefix tolerated
		{"0.1.0", "0.1.0-unstable.20261211.d85d37c", true}, // stable beats the stamp
		{"0.1.0-unstable.20261212.aaaaaaa", "0.1.0-unstable.20261211.d85d37c", true},
		{"0.1.0-unstable.20261211.d85d37c", "0.1.0", false}, // never downgrade
		{"", "0.1.0", false},
	}
	for _, c := range cases {
		if got := IsNewer(c.candidate, c.current); got != c.want {
			t.Errorf("IsNewer(%q, %q) = %v; want %v", c.candidate, c.current, got, c.want)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	if got := CompareVersions("0.2.0", "0.1.9"); got != 1 {
		t.Errorf("CompareVersions = %d, want 1", got)
	}
	if got := CompareVersions("1.0.0-rc.1", "1.0.0"); got != -1 {
		t.Errorf("CompareVersions prerelease = %d, want -1", got)
	}
}
