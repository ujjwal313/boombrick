package spotify

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// finds counts the Library's finds whose keys start with prefix.
func finds(l *Library, prefix string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for k := range l.finds {
		if strings.HasPrefix(k, prefix) {
			n++
		}
	}
	return n
}

// searched waits for q's answer and returns it.
func searched(t *testing.T, l *Library, q string) Results {
	t.Helper()
	var r Results
	waitFor(t, "the answer for "+q, func() bool {
		var have bool
		r, have, _ = l.Search(q)
		return have
	})
	return r
}

// A search is sent once the query has stood for 300 ms; one typed over
// before then is never sent.
func TestSearchWaitsForTyping(t *testing.T) {
	c := &fakeClient{asked: map[string]int{}}
	l, clk := library(t, c, openDB(t))
	if _, have, _ := l.Search("ra"); have {
		t.Fatal("an answer before asking")
	}
	clk.advance(100 * time.Millisecond)
	l.Search("rad")
	clk.advance(299 * time.Millisecond)
	if c.times("search:rad") != 0 {
		t.Fatal("sent before typing paused")
	}
	clk.advance(time.Millisecond)
	if r := searched(t, l, "rad"); len(r.Tracks) != 1 || r.Tracks[0].Title != "rad" {
		t.Fatalf("answer %+v", r)
	}
	if c.times("search:ra") != 0 || c.times("search:rad") != 1 {
		t.Fatalf("asked ra %d times, rad %d", c.times("search:ra"), c.times("search:rad"))
	}
	l.Search("rad")
	clk.advance(time.Second)
	if c.times("search:rad") != 1 {
		t.Fatal("an answer kept was asked for again")
	}
}

// A timer that is late doesn't hold the search: the next call past its time
// sends it.
func TestSearchSentByTheNextCall(t *testing.T) {
	c := &fakeClient{asked: map[string]int{}}
	l, clk := library(t, c, openDB(t))
	l.after = func(time.Duration, func()) func() bool { return func() bool { return true } } // never goes off
	l.Search("creep")
	clk.advance(300 * time.Millisecond)
	l.Search("creep")
	searched(t, l, "creep")
}

// A new search cancels the one sent before it; the old one's end is no
// failure, and its query is sent again when typed again.
func TestNewSearchCancelsTheOld(t *testing.T) {
	c := &fakeClient{asked: map[string]int{}, hold: make(chan struct{})}
	l, clk := library(t, c, openDB(t))
	l.Search("a")
	clk.advance(300 * time.Millisecond)
	waitFor(t, "a sent", func() bool { return c.times("search:a") == 1 })
	l.Search("b")
	clk.advance(300 * time.Millisecond)
	waitFor(t, "a cancelled", func() bool { return c.searchCtx("a").Err() != nil })
	close(c.hold)
	searched(t, l, "b")
	if _, have, err := l.Search("a"); have || err != nil {
		t.Fatalf("the cancelled search reads have %v, err %v", have, err)
	}
	clk.advance(300 * time.Millisecond)
	searched(t, l, "a")
}

// A failed search says why, isn't sent again for 30 s, and Retry clears it.
func TestSearchFailureAndRetry(t *testing.T) {
	boom := errors.New("context resolve answered 500")
	c := &fakeClient{asked: map[string]int{}, err: boom}
	l, clk := library(t, c, openDB(t))
	l.Search("q")
	clk.advance(300 * time.Millisecond)
	waitFor(t, "the failure", func() bool { _, _, err := l.Search("q"); return err == boom })
	clk.advance(time.Second)
	l.Search("q")
	clk.advance(time.Second)
	if c.times("search:q") != 1 {
		t.Fatalf("asked %d times within 30 s of failing", c.times("search:q"))
	}
	c.set(func() { c.err = nil })
	l.Retry()
	if _, have, err := l.Search("q"); have || err != nil {
		t.Fatalf("after Retry: have %v, err %v", have, err)
	}
	clk.advance(300 * time.Millisecond)
	searched(t, l, "q")
}

// An empty query asks nothing, and drops the search waiting.
func TestEmptySearchAsksNothing(t *testing.T) {
	c := &fakeClient{asked: map[string]int{}}
	l, clk := library(t, c, openDB(t))
	l.Search("tum")
	l.Search("  ")
	clk.advance(time.Second)
	if c.times("search:tum") != 0 || c.times("search:") != 0 {
		t.Fatal("asked")
	}
}

// An artist's page is asked for at once, kept, and asked again once ten
// minutes old, showing the old one meanwhile.
func TestArtistIsAskedOnceAndKept(t *testing.T) {
	const uri = "spotify:artist:4Z8W4fKeB5YxbusRsdQVPb"
	c := &fakeClient{asked: map[string]int{}}
	l, clk := library(t, c, openDB(t))
	waitFor(t, "the page", func() bool { _, have, _ := l.Artist(uri); return have })
	if pg, _, _ := l.Artist(uri); pg.URI != uri || c.times("artist:"+uri) != 1 {
		t.Fatalf("page %+v, asked %d times", pg, c.times("artist:"+uri))
	}
	clk.advance(10 * time.Minute)
	if _, have, _ := l.Artist(uri); !have {
		t.Fatal("the old page isn't shown while it is asked again")
	}
	waitFor(t, "asked again", func() bool { return c.times("artist:"+uri) == 2 })
}

// Sixteen artists' pages are kept, those looked at last.
func TestFindsKeepSixteen(t *testing.T) {
	c := &fakeClient{asked: map[string]int{}}
	l, _ := library(t, c, openDB(t))
	for i := range keepFinds + 1 {
		uri := "spotify:artist:" + strings.Repeat("x", i+1)
		waitFor(t, uri, func() bool { _, have, _ := l.Artist(uri); return have })
	}
	if n := finds(l, artistPrefix); n != keepFinds {
		t.Fatalf("%d pages kept", n)
	}
	if _, have, _ := l.Artist("spotify:artist:x"); have {
		t.Fatal("the page looked at longest ago is still kept")
	}
}

// Signing out, or in as someone else, forgets what was found.
func TestForgetDropsFinds(t *testing.T) {
	c := &fakeClient{asked: map[string]int{}}
	l, _ := library(t, c, openDB(t))
	waitFor(t, "the page", func() bool { _, have, _ := l.Artist("spotify:artist:a"); return have })
	l.forget()
	if n := finds(l, ""); n != 0 {
		t.Fatalf("%d finds after forgetting", n)
	}
}

// A refusal that lands after signing out is the old account's: it holds no
// search of the next.
func TestRefusalAfterForgetHoldsNothing(t *testing.T) {
	c := &fakeClient{asked: map[string]int{}, hold: make(chan struct{}), err: &Throttled{Wait: 45 * time.Second}}
	l, clk := library(t, c, openDB(t))
	l.Search("a")
	clk.advance(searchPause)
	waitFor(t, "a sent", func() bool { return c.times("search:a") == 1 })
	l.mu.Lock()
	e := l.finds[searchPrefix+"a"]
	l.mu.Unlock()
	l.forget()
	close(c.hold)
	waitFor(t, "a's end", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return !e.busy })
	l.mu.Lock()
	hold := l.searchHold
	l.mu.Unlock()
	if !hold.IsZero() {
		t.Fatalf("the old account's refusal holds searches until %v", hold)
	}
	c.set(func() { c.err = nil })
	l.Search("b")
	clk.advance(searchPause)
	searched(t, l, "b")
}

// Close stops the search waiting for typing to pause, and returns.
func TestCloseStopsTheSearchWaiting(t *testing.T) {
	c := &fakeClient{asked: map[string]int{}}
	l, clk := library(t, c, openDB(t))
	l.Search("q")
	done := make(chan struct{})
	go func() { l.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Close waits for the search's timer")
	}
	clk.advance(time.Second)
	if c.times("search:q") != 0 {
		t.Fatal("sent after Close")
	}
}

// throttledAt starts a search for q that Spotify refuses with a Throttled of
// wait, and returns once the library shows it.
func throttledAt(t *testing.T, c *fakeClient, l *Library, clk *clock, q string, wait time.Duration) {
	t.Helper()
	c.set(func() { c.err = &Throttled{Wait: wait} })
	l.Search(q)
	clk.advance(searchPause)
	waitFor(t, "the refusal", func() bool { _, _, err := l.Search(q); return err != nil })
	c.set(func() { c.err = nil })
}

// A refused search holds every search, not only its own query, for the wait
// Spotify gave.
func TestRefusalHoldsTheNextSearch(t *testing.T) {
	c := &fakeClient{asked: map[string]int{}}
	l, clk := library(t, c, openDB(t))
	throttledAt(t, c, l, clk, "a", 45*time.Second)
	l.Search("b")
	clk.advance(44*time.Second + 900*time.Millisecond)
	l.Search("b")
	if c.times("search:b") != 0 {
		t.Fatal("sent within the wait")
	}
	clk.advance(100 * time.Millisecond)
	searched(t, l, "b")
}

// Retry clears the refused query's error, but not the hold.
func TestRetryDoesNotLiftTheHold(t *testing.T) {
	c := &fakeClient{asked: map[string]int{}}
	l, clk := library(t, c, openDB(t))
	throttledAt(t, c, l, clk, "a", 45*time.Second)
	l.Retry()
	l.Search("a")
	clk.advance(44*time.Second + 900*time.Millisecond)
	l.Search("a")
	if c.times("search:a") != 1 {
		t.Fatalf("asked %d times within the wait", c.times("search:a"))
	}
	clk.advance(100 * time.Millisecond)
	searched(t, l, "a")
}

// A refusal with no Retry-After, which the client reads as KeyWait, holds
// for that.
func TestRefusalHoldsDefaultWait(t *testing.T) {
	c := &fakeClient{asked: map[string]int{}}
	l, clk := library(t, c, openDB(t))
	throttledAt(t, c, l, clk, "a", KeyWait)
	l.Search("b")
	clk.advance(KeyWait - 100*time.Millisecond)
	l.Search("b")
	if c.times("search:b") != 0 {
		t.Fatal("sent within the wait")
	}
	clk.advance(100 * time.Millisecond)
	searched(t, l, "b")
}
