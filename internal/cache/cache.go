package cache

import (
	"encoding/binary"
	"hash/fnv"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
)

type entry struct {
	msg     *dns.Msg
	expires time.Time
}

type Cache struct {
	mu     sync.RWMutex
	data   map[uint64]entry
	max    int
	minTTL int
}

func New(maxEntries, minTTL int) *Cache {
	if maxEntries < 1 {
		maxEntries = 1
	}
	return &Cache{data: make(map[uint64]entry), max: maxEntries, minTTL: minTTL}
}

// Key returns an FNV-64a hash of the qname (lowercased), qtype and qclass of
// every question in msg. Put only caches messages with a non-empty Question
// section, so no fallback is needed for empty Question.
func Key(msg *dns.Msg) uint64 {
	h := fnv.New64a()
	for _, q := range msg.Question {
		h.Write([]byte(strings.ToLower(q.Name)))
		binary.Write(h, binary.BigEndian, q.Qtype)
		binary.Write(h, binary.BigEndian, q.Qclass)
	}
	return h.Sum64()
}

func (c *Cache) Get(key uint64) (*dns.Msg, bool) {
	c.mu.RLock()
	e, ok := c.data[key]
	c.mu.RUnlock()
	if !ok || time.Now().After(e.expires) {
		if ok {
			c.mu.Lock()
			delete(c.data, key)
			c.mu.Unlock()
		}
		return nil, false
	}
	return e.msg.Copy(), true
}

func (c *Cache) Put(msg *dns.Msg) {
	if msg == nil || len(msg.Question) == 0 || msg.Rcode != dns.RcodeSuccess {
		return
	}
	// A truncated response is incomplete; caching it
	// would poison every later answer for this key.
	if msg.Truncated {
		return
	}
	ttl := minAnswerTTL(msg)
	if ttl <= 0 {
		return
	}
	if ttl < uint32(c.minTTL) {
		ttl = uint32(c.minTTL)
	}
	key := Key(msg)
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.data) >= c.max {
		// simple eviction: clear expired first, then random-ish delete
		now := time.Now()
		for k, e := range c.data {
			if now.After(e.expires) {
				delete(c.data, k)
			}
		}
		if len(c.data) >= c.max {
			for k := range c.data {
				delete(c.data, k)
				break
			}
		}
	}
	c.data[key] = entry{msg: msg.Copy(), expires: time.Now().Add(time.Duration(ttl) * time.Second)}
}

func minAnswerTTL(msg *dns.Msg) uint32 {
	var min uint32 = 1<<31 - 1
	found := false
	for _, rr := range msg.Answer {
		t := rr.Header().Ttl
		if !found || t < min {
			min = t
			found = true
		}
	}
	if !found {
		return 0
	}
	return min
}
