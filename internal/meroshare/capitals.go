package meroshare

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// FilterCapitals returns DPs whose name or code contains q (case-insensitive).
func FilterCapitals(caps []Capital, q string) []Capital {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return caps
	}
	var out []Capital
	for _, c := range caps {
		if strings.Contains(strings.ToLower(c.Name), q) || strings.Contains(c.Code, q) {
			out = append(out, c)
		}
	}
	return out
}

// ResolveCapital finds the DP matching an exact code, exact id, or a unique name fragment.
func ResolveCapital(caps []Capital, q string) (Capital, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return Capital{}, errors.New("DP code or name is required")
	}
	for _, c := range caps {
		if c.Code == q {
			return c, nil
		}
	}
	if id, err := strconv.Atoi(q); err == nil {
		for _, c := range caps {
			if c.ID == id {
				return c, nil
			}
		}
	}
	matches := FilterCapitals(caps, q)
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return Capital{}, fmt.Errorf("no DP matches %q; list DPs to find its code", q)
	default:
		names := make([]string, 0, 5)
		for i, m := range matches {
			if i == 5 {
				names = append(names, "...")
				break
			}
			names = append(names, fmt.Sprintf("%s (%s)", m.Name, m.Code))
		}
		return Capital{}, fmt.Errorf("%q matches %d DPs: %s; use the DP code", q, len(matches), strings.Join(names, ", "))
	}
}
