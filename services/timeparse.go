package services

import (
	"strings"
	"time"
)

// parseFirstTime returns the first successfully parsed time using the given
// layouts (nil when the input is blank or matches none of them).
func parseFirstTime(s string, layouts ...string) *time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return &t
		}
	}
	return nil
}
