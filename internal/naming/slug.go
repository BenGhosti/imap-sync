// Package naming turns human-readable names into safe filesystem slugs.
package naming

import "strings"

// Slugify returns a lowercase ASCII slug suitable for a directory name.
// Non-alphanumeric characters collapse into single dashes. The result is
// never empty and is capped at 60 bytes.
func Slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 60 {
		out = strings.TrimRight(out[:60], "-")
	}
	if out == "" {
		return "item"
	}
	return out
}
