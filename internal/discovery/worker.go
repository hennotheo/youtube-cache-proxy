package discovery

import (
	"context"
	"errors"
	"github.com/hennotheo/youtube-cache-proxy/internal/pace"
	"github.com/hennotheo/youtube-cache-proxy/internal/store"
	"log"
	"time"
)

// searchTimeout leaves time for the two lists of a channel, each read twice at most, and the pauses between them.
const searchTimeout = 3 * time.Minute

type Provider interface {
	Search(context.Context, store.SearchInput) ([]store.DiscoveryVideo, error)
}
type Worker struct {
	store    *store.Store
	provider Provider
	pages    *PageReader
	rhythm   *Rhythm
	wake     chan struct{}
	done     chan struct{}
	cancel   context.CancelFunc
}

// NewWorker runs the searches one by one and, between them, completes the videos with pages; nil when the provider gives everything.
func NewWorker(ctx context.Context, s *store.Store, p Provider, pages *PageReader) (*Worker, error) {
	if err := s.RecoverSearches(ctx); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	w := &Worker{store: s, provider: p, pages: pages, wake: make(chan struct{}, 1), done: make(chan struct{}), cancel: cancel}
	if pages != nil {
		w.rhythm = NewRhythm(pages.rhythm.pace)
	}
	go w.run(ctx)
	w.Notify()
	return w, nil
}
func (w *Worker) Notify() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}
func (w *Worker) Close() { w.cancel(); <-w.done }
func (w *Worker) run(ctx context.Context) {
	defer close(w.done)
	// The same loop does both, so a search never overwrites a page read meanwhile.
	var next <-chan time.Time
	if w.pages != nil {
		next = time.After(w.pages.rhythm.pace.next())
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-next:
			next = time.After(w.pages.readNext(ctx))
			continue
		case <-w.wake:
		}
		for ctx.Err() == nil {
			job, err := w.store.ClaimSearch(ctx)
			if errors.Is(err, store.ErrNotFound) {
				break
			}
			if err != nil {
				return
			} // Pending work remains durable for restart.
			callCtx, cancel := context.WithTimeout(ctx, searchTimeout)
			videos, err := w.provider.Search(callCtx, job.Input)
			cancel()
			if ctx.Err() != nil {
				return
			} // Marked interrupted on next startup.
			pause := w.searchPause(err)
			if err != nil {
				err = w.store.FailSearch(ctx, job.ID, failureCode(err), err.Error())
			} else {
				err = w.store.CompleteSearch(ctx, job.ID, videos)
			}
			if err != nil {
				return
			}
			if pace.Wait(ctx, pause) != nil {
				return
			}
		}
	}
}

// searchPause waits as a person would, and no page is opened meanwhile; an API needs less.
func (w *Worker) searchPause(err error) time.Duration {
	if w.rhythm == nil {
		return time.Second
	}
	pause := w.rhythm.next()
	if err != nil && failureCode(err) == codeBlocked {
		pause = blockedBreak.draw()
		log.Printf("discovery: YouTube blocks this address, nothing is read for %v", pause)
	}
	return pause
}

func failureCode(err error) string {
	var refusal *Error
	if errors.As(err, &refusal) {
		return refusal.Code
	}
	return codeUnavailable
}
