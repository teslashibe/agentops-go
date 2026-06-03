package agentops

import (
	"sync"
	"time"
)

// dedupeStore guards against duplicate filings in two ways:
//
//  1. A per-fingerprint lock serializes concurrent Captures of the *same*
//     error so a burst (N identical failures at once) can't race past the
//     Find→Create check and file N issues.
//  2. A short-TTL recent cache remembers fingerprint→issue across calls so a
//     recurrence within the window dedupes even before GitHub's search index
//     catches up (search is eventually consistent; a just-filed issue isn't
//     immediately discoverable).
//
// The zero value is not usable; construct via newDedupeStore.
type dedupeStore struct {
	ttl time.Duration
	now func() time.Time

	mu     sync.Mutex
	locks  map[string]*sync.Mutex
	recent map[string]recentEntry
}

type recentEntry struct {
	issue   Issue
	expires time.Time
}

func newDedupeStore(ttl time.Duration, now func() time.Time) *dedupeStore {
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	if now == nil {
		now = time.Now
	}
	return &dedupeStore{
		ttl:    ttl,
		now:    now,
		locks:  map[string]*sync.Mutex{},
		recent: map[string]recentEntry{},
	}
}

// lock acquires the per-fingerprint mutex and returns an unlock func. Callers
// must defer the returned func.
func (d *dedupeStore) lock(fp string) func() {
	d.mu.Lock()
	m, ok := d.locks[fp]
	if !ok {
		m = &sync.Mutex{}
		d.locks[fp] = m
	}
	d.mu.Unlock()

	m.Lock()
	return m.Unlock
}

// get returns a cached issue for fp if present and unexpired.
func (d *dedupeStore) get(fp string) (Issue, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	e, ok := d.recent[fp]
	if !ok {
		return Issue{}, false
	}
	if d.now().After(e.expires) {
		delete(d.recent, fp)
		return Issue{}, false
	}
	return e.issue, true
}

// put records (or refreshes) the issue for fp with the configured TTL. It also
// opportunistically evicts expired entries to bound memory.
func (d *dedupeStore) put(fp string, iss Issue) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.recent[fp] = recentEntry{issue: iss, expires: now.Add(d.ttl)}
	for k, e := range d.recent {
		if now.After(e.expires) {
			delete(d.recent, k)
		}
	}
}
