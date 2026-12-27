package switchboard

import (
	"container/list"
	"context"
	"mime"
	"net/http"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// A crowd at one app must not take it down. Each copy of an app works on so
// many page requests at once (its `concurrency`), a few more wait in line
// for a moment, first come first served, and the rest get the busy page at
// once. Without it unanswered requests pile up in the app until it runs out
// of memory, and per-address rate limits don't see a crowd that comes from
// thousands of addresses.
//
// Locks: b.mu (held for reading at least), then b.crowdMu. Nothing waits or
// does I/O under either.

// What the box does with a crowd (Table.Busy). "" is ModeCount.
const (
	ModeOff   = "off"   // nothing is limited or counted against the limit
	ModeCount = "count" // nothing is limited; what would have been is counted
	ModeOn    = "on"    // the limit holds
)

const (
	// DefaultConcurrency is how many page requests one copy of an app works
	// on at once when its `concurrency` is unset. A week of real traffic on
	// 84 apps went past 20 only for scrapers and test tools.
	DefaultConcurrency = 20
	// lineLength is how many more may wait for each copy.
	lineLength = 20
	// lineWait is how long one waits for a place.
	lineWait = time.Second
)

// Crowd is what one app environment's limit saw since the edge started.
type Crowd struct {
	Env         string    `json:"env" doc:"project/app, or project/app@preview"`
	Concurrency int       `json:"concurrency" doc:"Page requests one copy works on at once."`
	Copies      int       `json:"copies" doc:"Running copies; each has its own places."`
	Now         int       `json:"now" doc:"Page requests being worked on."`
	Peak        int       `json:"peak" doc:"The most at once, over all copies."`
	Waited      int64     `json:"waited" doc:"Requests that waited in line (mode count: would have)."`
	Refused     int64     `json:"refused" doc:"Requests that got the busy page (mode count: would have)."`
	LastRefused time.Time `json:"lastRefused,omitzero"`
}

type crowd struct {
	active map[string]int // instance name → counted requests under way
	line   list.List      // of *waiter
	waking int            // requests waiting for a sleeping app to start
	seen   Crowd
	warned time.Time
}

func (c *crowd) now() (n int) {
	for _, a := range c.active {
		n += a
	}
	return n
}

type waiter struct {
	el  *list.Element // nil once answered
	got chan admission
}

type verdict int

const (
	admitted    verdict = iota
	noInstances         // the app runs nowhere right now
	tooBusy
	visitorLeft
)

// admission is a request's place on an instance.
type admission struct {
	verdict verdict
	st      *Env
	in      Instance
	// leave gives the place back; the instance still counts as busy (a
	// deploy waits for it) until done, which also leaves.
	leave, done func()
}

func serving(st *Env) bool {
	return st != nil && !st.Stopped && !st.Sleeping && len(st.Instances) > 0
}

func (st *Env) concurrency() int {
	if st.Concurrency > 0 {
		return st.Concurrency
	}
	return DefaultConcurrency
}

func (b *Board) crowdOf(key string) *crowd {
	c := b.crowds[key]
	if c == nil {
		c = &crowd{active: map[string]int{}}
		b.crowds[key] = c
	}
	return c
}

// admit finds a request a place on the least busy instance of an
// environment, waiting in line for one when the limit holds.
func (b *Board) admit(ctx context.Context, key string, counted bool) admission {
	b.mu.RLock()
	st := b.t.Envs[key]
	if !serving(st) {
		b.mu.RUnlock()
		return admission{verdict: noInstances}
	}
	b.crowdMu.Lock()
	c := b.crowdOf(key)
	if !counted || b.t.Busy == ModeOff {
		in, _ := b.pick(st, c, false)
		a := b.hold(key, st, in, c, counted)
		b.crowdMu.Unlock()
		b.mu.RUnlock()
		return a
	}
	if b.t.Busy != ModeOn {
		n, copies := c.now(), len(st.Instances)
		switch {
		case n >= (st.concurrency()+lineLength)*copies:
			b.refused(key, c)
		case n >= st.concurrency()*copies:
			c.seen.Waited++
		}
		in, _ := b.pick(st, c, false)
		a := b.hold(key, st, in, c, true)
		b.crowdMu.Unlock()
		b.mu.RUnlock()
		return a
	}
	if in, ok := b.pick(st, c, true); ok && c.line.Len() == 0 {
		a := b.hold(key, st, in, c, true)
		b.crowdMu.Unlock()
		b.mu.RUnlock()
		return a
	}
	if c.line.Len() >= lineLength*len(st.Instances) {
		b.refused(key, c)
		b.crowdMu.Unlock()
		b.mu.RUnlock()
		return admission{verdict: tooBusy}
	}
	w := &waiter{got: make(chan admission, 1)}
	w.el = c.line.PushBack(w)
	c.seen.Waited++
	b.crowdMu.Unlock()
	b.mu.RUnlock()

	t := time.NewTimer(b.lineWait)
	defer t.Stop()
	select {
	case a := <-w.got:
		return a
	case <-t.C:
	case <-ctx.Done():
	}
	b.crowdMu.Lock()
	if w.el != nil {
		c.line.Remove(w.el)
		w.el = nil
		left := ctx.Err() != nil
		if !left {
			b.refused(key, c)
		}
		b.crowdMu.Unlock()
		if left {
			return admission{verdict: visitorLeft}
		}
		return admission{verdict: tooBusy}
	}
	b.crowdMu.Unlock()
	// A place came free in the same moment.
	a := <-w.got
	if a.verdict == admitted && ctx.Err() != nil {
		a.done()
		return admission{verdict: visitorLeft}
	}
	return a
}

// pick is the least busy instance, taking turns between equals; with limited,
// among those that have a place free.
func (b *Board) pick(st *Env, c *crowd, limited bool) (Instance, bool) {
	best, bestN := -1, int64(0)
	start := int(b.rr.Add(1) % uint64(len(st.Instances)))
	for i := range st.Instances {
		j := (start + i) % len(st.Instances)
		name := st.Instances[j].Name
		if limited && c.active[name] >= st.concurrency() {
			continue
		}
		if n := b.inflight[name].Load(); best < 0 || n < bestN {
			best, bestN = j, n
		}
	}
	if best < 0 {
		return Instance{}, false
	}
	return st.Instances[best], true
}

// hold counts a request in on an instance.
func (b *Board) hold(key string, st *Env, in Instance, c *crowd, counted bool) admission {
	cnt := b.inflight[in.Name]
	cnt.Add(1)
	leave := func() {}
	if counted {
		c.active[in.Name]++
		c.seen.Peak = max(c.seen.Peak, c.now())
		leave = sync.OnceFunc(func() {
			b.mu.RLock()
			defer b.mu.RUnlock()
			b.crowdMu.Lock()
			defer b.crowdMu.Unlock()
			if c.active[in.Name]--; c.active[in.Name] == 0 {
				delete(c.active, in.Name)
			}
			b.letIn(key, c)
		})
	}
	return admission{st: st, in: in, leave: leave, done: func() { leave(); cnt.Add(-1) }}
}

// letIn gives free places to those who waited longest.
func (b *Board) letIn(key string, c *crowd) {
	st := b.t.Envs[key]
	for e := c.line.Front(); e != nil; e = c.line.Front() {
		a := admission{verdict: noInstances}
		if serving(st) {
			in, ok := b.pick(st, c, b.t.Busy == ModeOn)
			if !ok {
				return
			}
			a = b.hold(key, st, in, c, true)
		}
		w := c.line.Remove(e).(*waiter)
		w.el = nil
		w.got <- a
	}
}

// tableChanged lets waiting requests in on new instances, and forgets
// environments that are gone. The caller holds b.mu.
func (b *Board) tableChanged() {
	b.crowdMu.Lock()
	defer b.crowdMu.Unlock()
	for key, c := range b.crowds {
		b.letIn(key, c)
		if b.t.Envs[key] == nil && len(c.active) == 0 && c.waking == 0 {
			delete(b.crowds, key)
		}
	}
}

func (b *Board) refused(key string, c *crowd) {
	now := time.Now()
	c.seen.Refused++
	c.seen.LastRefused = now
	if now.Sub(c.warned) >= time.Minute {
		c.warned = now
		b.log.Warn("switchboard: more requests at once than the app takes", "env", key, "enforced", b.t.Busy == ModeOn, "now", c.now(), "refused", c.seen.Refused)
	}
}

// startWaking counts a request that waits for a sleeping app to start; false
// when as many wait already as the app would take in.
func (b *Board) startWaking(key string, counted bool) (done func(), ok bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	st := b.t.Envs[key]
	if !counted || st == nil || b.t.Busy != ModeOn {
		return func() {}, true
	}
	b.crowdMu.Lock()
	defer b.crowdMu.Unlock()
	c := b.crowdOf(key)
	if c.waking >= st.concurrency()+lineLength {
		b.refused(key, c)
		return nil, false
	}
	c.waking++
	return func() {
		b.crowdMu.Lock()
		c.waking--
		b.crowdMu.Unlock()
	}, true
}

// Crowds is what every app's limit saw since the edge started.
func (b *Board) Crowds() []Crowd {
	b.mu.RLock()
	defer b.mu.RUnlock()
	b.crowdMu.Lock()
	defer b.crowdMu.Unlock()
	out := make([]Crowd, 0, len(b.crowds))
	for key, c := range b.crowds {
		st := b.t.Envs[key]
		if st == nil {
			continue
		}
		s := c.seen
		s.Env, s.Concurrency, s.Copies, s.Now = key, st.concurrency(), len(st.Instances), c.now()
		out = append(out, s)
	}
	return out
}

// imageRoutes resize pictures: one page asks for dozens at once.
var imageRoutes = []string{"/_next/image", "/_image", "/_vercel/image", "/_ipx/"}

// isWork reports whether a request counts toward the limit: pages, API calls
// and form posts do. Files don't, by their name: a page loads dozens of them
// in one go, and they cost an app little.
func isWork(p, prefix string) bool {
	p = strings.TrimPrefix(p, prefix)
	for _, r := range imageRoutes {
		if strings.HasPrefix(p, r) {
			return false
		}
	}
	switch ext := strings.ToLower(path.Ext(p)); ext {
	case "", ".", ".html", ".htm", ".php":
		return true
	default:
		return strings.Trim(ext[1:], "abcdefghijklmnopqrstuvwxyz0123456789") != ""
	}
}

// worksNoMore reports a response whose place is free once it begins: a live
// connection, which stays open for hours, and a download, whose pace is the
// visitor's connection. Pages and data hold theirs to the end, because an
// app may still be rendering while it sends.
func worksNoMore(res *http.Response) bool {
	if res.StatusCode == http.StatusSwitchingProtocols {
		return true
	}
	t, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	switch kind, _, _ := strings.Cut(t, "/"); kind {
	case "image", "video", "audio", "font":
		return true
	}
	switch t {
	case "text/event-stream", "application/pdf", "application/zip", "application/octet-stream":
		return true
	}
	return false
}

type crowdState struct {
	crowdMu  sync.Mutex
	crowds   map[string]*crowd
	lineWait time.Duration
	rr       atomic.Uint64 // rotates ties between instances
}
