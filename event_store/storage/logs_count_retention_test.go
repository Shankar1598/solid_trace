package storage

import (
	"errors"
	"maps"
	"testing"
)

func TestTheCountsKeepTheLongerOfLogRetentionAndAYear(t *testing.T) {
	failed := errors.New("Console's settings are unavailable")
	for _, tc := range []struct {
		name         string
		logRetention map[uint32]int
		err          error
		want         map[uint32]int
	}{
		{"a shorter Log Retention keeps the counts a year", map[uint32]int{123: 3}, nil, map[uint32]int{123: 365}},
		{"a longer Log Retention keeps the counts as long", map[uint32]int{123: 400}, nil, map[uint32]int{123: 400}},
		{"no valid Retention stays 0", map[uint32]int{123: 0}, nil, map[uint32]int{123: 0}},
		{"a deleted Project, absent from the Log Retention, stays absent", map[uint32]int{123: 3}, nil, map[uint32]int{123: 365}},
		{"an error of the Log Retention passes through", nil, failed, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := CountRetention(func() (map[uint32]int, error) { return tc.logRetention, tc.err })()
			if !errors.Is(err, tc.err) {
				t.Errorf("Expected the error %v, got %v", tc.err, err)
			}
			if !maps.Equal(got, tc.want) {
				t.Errorf("Expected the counts' Retention %v, got %v", tc.want, got)
			}
		})
	}
}
