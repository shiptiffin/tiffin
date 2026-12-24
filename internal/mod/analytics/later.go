package analytics

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/shiptiffin/tiffin/internal/platform"
)

// What visitors do is told once: where a first visit came from, a return
// from checkout, a sign-up. While the database is down it waits here.

const maxPending = 10000

type pendingWrite struct {
	what, project string
	write         func(context.Context) error
}

type pending struct {
	mu   sync.Mutex
	list []pendingWrite
}

// later writes now, or once the database is back, in the order asked.
func (m *Module) later(ctx context.Context, what, project string, write func(context.Context) error) error {
	q := &m.pending
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.list) == 0 {
		if err := write(ctx); !errors.Is(err, platform.ErrDatabaseStarting) {
			return err
		}
	}
	if len(q.list) >= maxPending {
		return errors.New("too many writes wait for the database")
	}
	q.list = append(q.list, pendingWrite{what, project, write})
	return nil
}

func (m *Module) laterLoop(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.workLater(ctx)
		}
	}
}

// workLater writes what waited, up to the first that still can't be.
func (m *Module) workLater(ctx context.Context) {
	q := &m.pending
	for ctx.Err() == nil {
		q.mu.Lock()
		if len(q.list) == 0 {
			q.mu.Unlock()
			return
		}
		w := q.list[0]
		err := w.write(ctx)
		if errors.Is(err, platform.ErrDatabaseStarting) || ctx.Err() != nil {
			q.mu.Unlock()
			return
		}
		q.list = q.list[1:]
		q.mu.Unlock()
		if err != nil {
			m.p.Log.Error("analytics: "+w.what+" that waited for the database", "project", w.project, "err", err)
		}
	}
}
