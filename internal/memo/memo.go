// Package memo keeps results of expensive pure functions of text, so that a
// display that is drawn again works only on what has changed.
package memo

import (
	"container/list"
	"crypto/sha256"
	"encoding/binary"
	"sync"
)

// Key stands for the whole input of a function. Two inputs never share one, so
// a result that was masked is never taken for another text.
type Key [sha256.Size]byte

// Of is the key of an input made of parts.
func Of(parts ...string) Key {
	h := sha256.New()
	var size [8]byte
	for _, p := range parts {
		binary.BigEndian.PutUint64(size[:], uint64(len(p)))
		h.Write(size[:])
		h.Write([]byte(p))
	}
	var k Key
	h.Sum(k[:0])
	return k
}

// Cache holds results up to a number of bytes and forgets the ones that were
// not used for the longest time. It is safe for concurrent use.
type Cache[V any] struct {
	limit int

	mu   sync.Mutex
	size int
	rows map[Key]*list.Element
	used list.List // newest first
}

type row[V any] struct {
	key   Key
	value V
	size  int
}

func New[V any](limit int) *Cache[V] {
	return &Cache[V]{limit: limit, rows: map[Key]*list.Element{}}
}

func (c *Cache[V]) Get(k Key) (value V, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.rows[k]
	if e == nil {
		return value, false
	}
	c.used.MoveToFront(e)
	return e.Value.(row[V]).value, true
}

// Put keeps a value of about size bytes. Nobody may change it afterwards.
func (c *Cache[V]) Put(k Key, value V, size int) {
	size += 128 // the row itself
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rows[k] != nil || size > c.limit {
		return
	}
	c.rows[k] = c.used.PushFront(row[V]{k, value, size})
	for c.size += size; c.size > c.limit; {
		last := c.used.Remove(c.used.Back()).(row[V])
		delete(c.rows, last.key)
		c.size -= last.size
	}
}
