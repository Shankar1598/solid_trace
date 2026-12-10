package normalise

import (
	"encoding/hex"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"
)

func parseString(raw json.RawMessage) (string, bool) {
	var s string
	err := json.Unmarshal(raw, &s)
	return s, err == nil
}

var levels = map[string]string{
	"trace": "trace",
	"debug": "debug",
	"info":  "info",
	"warn":  "warn",
	"error": "error",
	"fatal": "fatal",

	"warning":   "warn",
	"err":       "error",
	"critical":  "fatal",
	"crit":      "fatal",
	"panic":     "fatal",
	"emergency": "fatal",
	"notice":    "info",
}

func parseLevel(raw json.RawMessage) (string, bool) {
	s, ok := parseString(raw)
	if !ok {
		return "", false
	}
	l, ok := levels[strings.ToLower(s)]
	return l, ok
}

func hexID(digits int) func(json.RawMessage) (string, bool) {
	return func(raw json.RawMessage) (string, bool) {
		s, ok := parseString(raw)
		if !ok || len(s) != digits {
			return "", false
		}
		if _, err := hex.DecodeString(s); err != nil {
			return "", false
		}
		return strings.ToLower(s), true
	}
}

func (r Receipt) InWindow(t time.Time) bool {
	oldest := r.At.AddDate(0, 0, -r.RetentionDays)
	return !t.Before(oldest) && !t.After(r.At.Add(maxAhead))
}

func parseTime(raw json.RawMessage) (time.Time, bool) {
	if s, ok := parseString(raw); ok {
		return parseISO8601(s)
	}
	return parseEpoch(string(raw))
}

var iso8601Layouts = []string{
	"2006-01-02T15:04:05Z07:00",
	"2006-01-02T15:04:05Z0700",
	"2006-01-02T15:04:05Z07",
	"2006-01-02T15:04:05",
}

func parseISO8601(s string) (time.Time, bool) {
	// RFC 3339 allows a lower-case t and z, and a space for the T.
	s = strings.ToUpper(s)
	if len(s) > 10 && s[10] == ' ' {
		s = s[:10] + "T" + s[11:]
	}
	for _, layout := range iso8601Layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

var epochUnits = []struct {
	below  float64
	unit   time.Duration
	digits int
}{
	{1e11, time.Second, 9},
	{1e14, time.Millisecond, 6},
	{1e17, time.Microsecond, 3},
	{math.Inf(1), time.Nanosecond, 0},
}

func parseEpoch(number string) (time.Time, bool) {
	f, err := strconv.ParseFloat(number, 64)
	if err != nil {
		return time.Time{}, false
	}
	i := 0
	for math.Abs(f) >= epochUnits[i].below {
		i++
	}
	e := epochUnits[i]

	if strings.ContainsAny(number, "eE") {
		nanos := f * float64(e.unit)
		if math.Abs(nanos) >= math.MaxInt64 {
			return time.Time{}, false
		}
		return time.Unix(0, int64(nanos)).UTC(), true
	}

	whole, fraction, _ := strings.Cut(number, ".")
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || w > math.MaxInt64/int64(e.unit)-1 || w < math.MinInt64/int64(e.unit)+1 {
		return time.Time{}, false
	}
	nanos := w * int64(e.unit)
	if fraction = (fraction + "000000000")[:e.digits]; fraction != "" {
		part, _ := strconv.ParseInt(fraction, 10, 64)
		if strings.HasPrefix(whole, "-") {
			part = -part
		}
		nanos += part
	}
	return time.Unix(0, nanos).UTC(), true
}
