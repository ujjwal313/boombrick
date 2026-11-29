package spotify

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

// Searches and artists' pages are kept in memory only, the keepFinds looked
// at last of each kind. A search is sent once typing has paused for
// searchPause, and cancels the search sent before it.
const (
	searchPause = 300 * time.Millisecond
	keepFinds   = 16
	findFor     = 30 * time.Second // one asking's limit
	// A search's key in finds starts with searchPrefix, an artist's page's
	// with artistPrefix; the query or the URI follows.
	searchPrefix = "search:"
	artistPrefix = "artist:"
)

// find is a search's answer or an artist's page as known.
type find struct {
	body  any // Results or ArtistPage
	have  bool
	at    time.Time // when body came
	err   error     // the last asking's failure, cleared by a success or by Retry
	tried time.Time // when the last asking ended, unless it was cancelled
	busy  bool
	used  uint64 // its place in the calls for finds, when last asked for
}

// Search is what Spotify found for q. have is false until q's answer has
// come, even when an earlier query's comes meanwhile, which is kept as its
// own; err is the last asking's failure. q is sent once it has stood for
// searchPause, as typing pauses. An empty q asks nothing, and drops the
// search waiting to be sent.
func (l *Library) Search(q string) (Results, bool, error) {
	q = strings.TrimSpace(q)
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.finds[searchPrefix+q]
	if e != nil {
		l.uses++
		e.used = l.uses
	}
	switch {
	case q == "" || !l.dueFind(e):
		l.wait("")
	case q != l.want:
		l.wait(q)
	case !l.now().Before(l.wantAt):
		l.sendSearch() // the timer is late
	}
	if e == nil {
		return Results{}, false, nil
	}
	r, _ := e.body.(Results)
	return r, e.have, e.err
}

// Artist is the page of the artist at uri, as Search but asked for at once.
func (l *Library) Artist(uri string) (ArtistPage, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	key := artistPrefix + uri
	e := l.finds[key]
	if e == nil {
		e = &find{}
		l.finds[key] = e
	}
	l.uses++
	e.used = l.uses
	if l.dueFind(e) {
		l.askFind(l.ctx, key, e, func(ctx context.Context) (any, error) { return l.c.Artist(ctx, uri) })
		l.trimFinds(artistPrefix)
	}
	pg, _ := e.body.(ArtistPage)
	return pg, e.have, e.err
}

// dueFind reports whether e, nil for one not asked for yet, is to be asked
// for: it is missing or old, isn't being asked for, and didn't fail within
// retryAfter. Nothing is due after Close. Called with mu held.
func (l *Library) dueFind(e *find) bool {
	if l.ctx.Err() != nil {
		return false
	}
	if e == nil {
		return true
	}
	now := l.now()
	if e.busy || e.err != nil && now.Sub(e.tried) < holdFor(e.err) {
		return false
	}
	return !e.have || now.Sub(e.at) >= fresh
}

// askFind starts asking for e with fetch on a goroutine, under ctx. Called
// with mu held.
func (l *Library) askFind(ctx context.Context, key string, e *find, fetch func(context.Context) (any, error)) {
	e.busy = true
	gen := l.gen
	l.wg.Go(func() { l.fillFind(ctx, key, e, gen, fetch) })
}

// fillFind asks for e and keeps the answer. A failure keeps what was had,
// with the error. An asking cancelled, by a newer search or by Close, is no
// failure and leaves e as it was; its end is still signalled, unless by
// Close, as its query may have been typed again meanwhile. An answer that
// comes after a forget is the old account's: neither it nor its refusal's
// hold is kept.
func (l *Library) fillFind(ctx context.Context, key string, e *find, gen int, fetch func(context.Context) (any, error)) {
	actx, cancel := context.WithTimeout(ctx, findFor)
	v, err := fetch(actx)
	cancel()
	cancelled := err != nil && ctx.Err() != nil
	l.mu.Lock()
	e.busy = false
	if !cancelled && gen == l.gen {
		e.tried = l.now()
		if err != nil {
			e.err = err
			var th *Throttled
			if errors.As(err, &th) && strings.HasPrefix(key, searchPrefix) {
				l.searchHold = e.tried.Add(th.Wait)
			}
		} else {
			e.body, e.have, e.at, e.err = v, true, e.tried, nil
		}
	}
	closed := l.ctx.Err() != nil
	l.mu.Unlock()
	if closed {
		return
	}
	if err != nil && !cancelled {
		l.log.Warn("spotify search", "key", key, "err", err)
	}
	l.signal()
}

// wait makes q the search waiting for typing to pause, "" for none, and sets
// the timer that sends it. The timer counts in wg until it has gone off or
// been stopped, so Close waits for it too. Called with mu held.
func (l *Library) wait(q string) {
	if q == l.want {
		return
	}
	l.want = q
	l.typed++
	if l.timer != nil && l.timer() {
		l.wg.Done() // it won't go off
	}
	l.timer = nil
	if q == "" {
		return
	}
	d := max(searchPause, l.searchHold.Sub(l.now()))
	l.wantAt = l.now().Add(d)
	n := l.typed
	l.wg.Add(1)
	l.timer = l.after(d, func() {
		defer l.wg.Done()
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.typed == n && l.ctx.Err() == nil {
			l.sendSearch()
		}
	})
}

// sendSearch sends the search waiting, cancelling the one sent before it.
// Called with mu held.
func (l *Library) sendSearch() {
	q := l.want
	if l.now().Before(l.searchHold) {
		l.want = "" // a refusal came since it was set; wait out the hold
		l.wait(q)
		return
	}
	l.wait("")
	if l.halt != nil {
		l.halt()
	}
	ctx, halt := context.WithCancel(l.ctx)
	l.halt = halt
	key := searchPrefix + q
	e := l.finds[key]
	if e == nil {
		e = &find{}
		l.finds[key] = e
	}
	l.uses++
	e.used = l.uses
	l.askFind(ctx, key, e, func(ctx context.Context) (any, error) { return l.c.Search(ctx, q) })
	l.trimFinds(searchPrefix)
}

// trimFinds drops the finds whose keys start with prefix past the keepFinds
// asked for last, leaving any being asked for. Called with mu held.
func (l *Library) trimFinds(prefix string) {
	var keys []string
	for k := range l.finds {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	if len(keys) <= keepFinds {
		return
	}
	slices.SortFunc(keys, func(a, b string) int { return cmp.Compare(l.finds[b].used, l.finds[a].used) })
	for _, k := range keys[keepFinds:] {
		if !l.finds[k].busy {
			delete(l.finds, k)
		}
	}
}

// holdFor is how long a find that failed with err isn't asked for again: a
// refusal's Wait when it is longer than retryAfter.
func holdFor(err error) time.Duration {
	var th *Throttled
	if errors.As(err, &th) {
		return max(retryAfter, th.Wait)
	}
	return retryAfter
}

func afterFunc(d time.Duration, f func()) func() bool { return time.AfterFunc(d, f).Stop }
