package discovery

import (
	"sync"
	"time"
)

// DefaultCacheTTL is how long a cached Treg response stays fresh.
const DefaultCacheTTL = 24 * time.Hour

type cacheEntry struct {
	value   []byte
	expires time.Time
}

// Cache is a small in-memory TTL cache for Treg responses. Keys are
// sha256(toolID + canonical params), so an identical lookup is served locally
// instead of paying for the same call twice. The zero value is usable and
// defaults to a 24h TTL.
type Cache struct {
	mu      sync.Mutex
	ttl     time.Duration
	now     func() time.Time
	entries map[string]cacheEntry
}

// NewCache returns a cache with the given TTL. A non-positive TTL selects
// DefaultCacheTTL.
func NewCache(ttl time.Duration) *Cache {
	if ttl <= 0 {
		ttl = DefaultCacheTTL
	}
	return &Cache{
		ttl:     ttl,
		now:     time.Now,
		entries: make(map[string]cacheEntry),
	}
}

func (c *Cache) clock() time.Time {
	if c != nil && c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *Cache) effectiveTTL() time.Duration {
	if c != nil && c.ttl > 0 {
		return c.ttl
	}
	return DefaultCacheTTL
}

// Get returns a copy of the cached value for key if it exists and has not
// expired.
func (c *Cache) Get(key string) ([]byte, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		return nil, false
	}
	entry, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	if !c.clock().Before(entry.expires) {
		delete(c.entries, key)
		return nil, false
	}
	out := make([]byte, len(entry.value))
	copy(out, entry.value)
	return out, true
}

// Put stores a copy of value under key for the cache's TTL.
func (c *Cache) Put(key string, value []byte) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]cacheEntry)
	}
	cp := make([]byte, len(value))
	copy(cp, value)
	c.entries[key] = cacheEntry{
		value:   cp,
		expires: c.clock().Add(c.effectiveTTL()),
	}
}
