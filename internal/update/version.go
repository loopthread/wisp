package update

import (
	"strings"

	"golang.org/x/mod/semver"
)

// canonical normalises a version for x/mod/semver, which expects exactly
// one leading "v". Wisp versions are stored without it.
func canonical(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(strings.TrimPrefix(v, "V"), "v")
	if v == "" {
		return ""
	}
	return "v" + v
}

// CompareVersions returns -1, 0 or +1 for a < b, a == b, a > b using SemVer
// precedence (prereleases sort below their release).
func CompareVersions(a, b string) int {
	return semver.Compare(canonical(a), canonical(b))
}

// IsNewer reports whether candidate is strictly newer than current.
func IsNewer(candidate, current string) bool {
	if canonical(candidate) == "" {
		return false
	}
	if canonical(current) == "" {
		return true
	}
	return semver.Compare(canonical(candidate), canonical(current)) > 0
}
