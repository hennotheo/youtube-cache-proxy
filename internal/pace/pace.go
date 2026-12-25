// Package pace spaces out what the service asks of YouTube.
package pace

import (
	"context"
	"math/rand"
	"time"
)

// Random returns an inclusive random whole-second duration from the range.
func Random(minimum, maximum time.Duration) time.Duration {
	if maximum <= minimum {
		return minimum
	}
	minimumSeconds := int64(minimum / time.Second)
	maximumSeconds := int64(maximum / time.Second)
	return time.Duration(minimumSeconds+rand.Int63n(maximumSeconds-minimumSeconds+1)) * time.Second
}

// Wait waits for the requested interval or until the context ends.
func Wait(ctx context.Context, duration time.Duration) error {
	if duration <= 0 {
		return nil
	}
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
