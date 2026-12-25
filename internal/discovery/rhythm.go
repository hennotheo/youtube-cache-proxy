package discovery

import (
	"log"
	"math/rand"
	"time"

	"github.com/hennotheo/youtube-cache-proxy/internal/pace"
)

// span is a range that a pause is drawn from.
type span struct{ min, max time.Duration }

func (s span) draw() time.Duration { return pace.Random(s.min, s.max) }

const (
	// minSeries and maxSeries bound the reads made close together, as those of a person looking for something.
	minSeries = 8
	maxSeries = 15
)

// breaks follow the series, longer and longer while reads remain, then start over.
var breaks = []span{
	{20 * time.Minute, 30 * time.Minute},
	{45 * time.Minute, 90 * time.Minute},
	{3 * time.Hour, 6 * time.Hour},
}

// Rhythm reads YouTube as a person would: a series of reads a few seconds apart, then a break. It is kept in memory,
// so a restart of the service begins a new series.
type Rhythm struct {
	pace   Pace
	now    func() time.Time
	left   int
	taken  int
	rested time.Time
}

// NewRhythm returns a rhythm whose reads of a series are separated by this pace.
func NewRhythm(pause Pace) *Rhythm { return &Rhythm{pace: pause, now: time.Now} }

// next says how long to wait after a read.
func (r *Rhythm) next() time.Duration {
	// Doing nothing for long enough is a break too.
	if r.now().Sub(r.rested) >= breaks[0].min {
		r.left, r.taken = series(), 0
	}
	r.left--
	pause := r.pace.next()
	if r.left <= 0 {
		pause = breaks[r.taken].draw()
		r.left, r.taken = series(), (r.taken+1)%len(breaks)
		log.Printf("discovery: break of %v after a series of reads", pause)
	}
	r.rested = r.now().Add(pause)
	return pause
}

func series() int { return minSeries + rand.Intn(maxSeries-minSeries+1) }
