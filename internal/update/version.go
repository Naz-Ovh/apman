package update

import "strings"

func CompareVersions(a, b string) int {
	parts := func(s string) []string {
		s = strings.TrimSpace(s)
		if strings.HasPrefix(s, "v") || strings.HasPrefix(s, "V") {
			s = s[1:]
		}
		return strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune(".-_+ ", r) })
	}
	digit := func(s string) bool {
		if s == "" {
			return false
		}
		for _, r := range s {
			if r < '0' || r > '9' {
				return false
			}
		}
		return true
	}
	x, y := parts(a), parts(b)
	for i := 0; i < len(x) || i < len(y); i++ {
		if i >= len(x) {
			if !digit(y[i]) {
				return 1
			}
			x = append(x, "0")
		}
		if i >= len(y) {
			if !digit(x[i]) {
				return -1
			}
			y = append(y, "0")
		}
		p, q := x[i], y[i]
		pd, qd := digit(p), digit(q)
		if pd != qd {
			if pd {
				return 1
			}
			return -1
		}
		if pd {
			p = strings.TrimLeft(p, "0")
			q = strings.TrimLeft(q, "0")
			if len(p) < len(q) {
				return -1
			}
			if len(p) > len(q) {
				return 1
			}
		} else {
			p = strings.ToLower(p)
			q = strings.ToLower(q)
		}
		if p < q {
			return -1
		}
		if p > q {
			return 1
		}
	}
	return 0
}
