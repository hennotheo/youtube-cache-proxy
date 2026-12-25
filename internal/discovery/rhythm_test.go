package discovery

import (
	"testing"
	"time"
)

// clockwork is a rhythm whose clock moves by each pause, then by the time without work.
func clockwork() (*Rhythm, func(idle time.Duration) time.Duration) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	r := NewRhythm(Pace{Min: 10 * time.Second, Max: 30 * time.Second})
	r.now = func() time.Time { return now }
	return r, func(idle time.Duration) time.Duration {
		pause := r.next()
		now = now.Add(pause + idle)
		return pause
	}
}

func TestSeriesAreFollowedByLongerAndLongerBreaksThenStartOver(t *testing.T) {
	_, read := clockwork()
	for round, expected := range append(breaks, breaks...) {
		reads := 1
		pause := read(5 * time.Second)
		for ; pause <= 30*time.Second; pause = read(5 * time.Second) {
			if pause < 10*time.Second {
				t.Fatalf("pause of %v within a series", pause)
			}
			reads++
		}
		if reads < minSeries || reads > maxSeries {
			t.Fatalf("series %d has %d reads", round, reads)
		}
		if pause < expected.min || pause > expected.max {
			t.Fatalf("break %d lasts %v, want %v", round, pause, expected)
		}
	}
}

func TestATimeWithoutWorkCountsAsABreak(t *testing.T) {
	_, read := clockwork()
	for range 5 * maxSeries {
		if pause := read(20 * time.Minute); pause > 30*time.Second {
			t.Fatalf("break of %v although the reads are spread out", pause)
		}
	}
}

func TestADayStaysUnderTwoHundredReads(t *testing.T) {
	r, read := clockwork()
	start, reads := r.now(), 0
	for r.now().Sub(start) < 10*24*time.Hour {
		read(5 * time.Second)
		reads++
	}
	if perDay := reads / 10; perDay < 90 || perDay > 200 {
		t.Fatalf("%d reads a day", perDay)
	}
}
