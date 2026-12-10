package storage

import (
	"cmp"
	"iter"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/solidtrace/event_store/models"
)

const keyCountsKept = 1000

type AttributeType string

const (
	StringAttribute AttributeType = "string"
	NumberAttribute AttributeType = "number"
	BoolAttribute   AttributeType = "bool"
	JSONAttribute   AttributeType = "json"
)

var countedTypes = []AttributeType{BoolAttribute, NumberAttribute, StringAttribute}

func LogDay(t time.Time) time.Time {
	return t.UTC().Truncate(24 * time.Hour)
}

func FirstLogDayKept(now time.Time, days int) time.Time {
	return LogDay(now.AddDate(0, 0, -days))
}

func LogDayPassesRetention(day time.Time, days int) time.Time {
	return LogDay(day).AddDate(0, 0, days+1)
}

func dayString(day time.Time) string {
	return day.UTC().Format(time.DateOnly)
}

func latestTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func earliestTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

type typedKey struct {
	Type AttributeType
	Key  string
}

func (k typedKey) compare(other typedKey) int {
	return cmp.Or(cmp.Compare(k.Type, other.Type), cmp.Compare(k.Key, other.Key))
}

func countable(key string) bool {
	return !strings.ContainsRune(key, 0) && utf8.ValidString(key)
}

func logKeys(log models.Log) []typedKey {
	var keys []typedKey
	for _, t := range countedTypes {
		for _, key := range slices.Sorted(attributeNames(log.Attributes, t)) {
			if countable(key) {
				keys = append(keys, typedKey{t, key})
			}
		}
	}
	return keys
}

func attributeNames(a models.Attributes, t AttributeType) iter.Seq[string] {
	switch t {
	case StringAttribute:
		return maps.Keys(a.String)
	case NumberAttribute:
		return maps.Keys(a.Number)
	case BoolAttribute:
		return maps.Keys(a.Bool)
	default:
		return maps.Keys(a.JSON)
	}
}

func mergeKeyCounts(counts, batch map[typedKey]int64, keep int) (changed, evicted []typedKey) {
	var floor int64
	if len(counts) >= keep {
		floor = slices.Min(slices.Collect(maps.Values(counts)))
	}
	for key, n := range batch {
		if current, ok := counts[key]; ok {
			counts[key] = current + n
		} else {
			counts[key] = floor + n
		}
	}

	if len(counts) > keep {
		ranked := slices.SortedFunc(maps.Keys(counts), func(a, b typedKey) int {
			return cmp.Or(cmp.Compare(counts[b], counts[a]), a.compare(b))
		})
		evicted = ranked[keep:]
		for _, key := range evicted {
			delete(counts, key)
		}
	}
	for key := range batch {
		if _, ok := counts[key]; ok {
			changed = append(changed, key)
		}
	}
	return changed, evicted
}
