package store

import (
	"strconv"
	"time"
)

func parseDate(date string) (time.Time, error) {
	return time.Parse("2006-01-02", date)
}

// since returns the duration since an ISO-8601 timestamp; unparseable values
// are treated as "long ago" so callers never block a save.
func since(ts string) time.Duration {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return time.Hour
	}
	d := time.Since(t)
	if d < 0 {
		return 0
	}
	return d
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }
