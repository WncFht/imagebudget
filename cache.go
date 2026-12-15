package imagebudget

import (
	"container/list"
	"crypto/sha256"
	"sync"
)

// One engine, one fixed policy. The LRU owns only the replacement bytes,
// never a slice of the original request. A nil result is cached too.
type Engine struct {
	original bool
	max      int
	mu       sync.Mutex
	lru      list.List
	items    map[[32]byte]*list.Element
	used     int
}
type entry struct {
	key  [32]byte
	data []byte
}

func New(original bool, capacity int) *Engine {
	return &Engine{original: original, max: capacity, items: make(map[[32]byte]*list.Element)}
}
func (e *Engine) lookup(src []byte) ([]byte, bool) {
	key := sha256.Sum256(src)
	e.mu.Lock()
	defer e.mu.Unlock()
	if hit := e.items[key]; hit != nil {
		e.lru.MoveToFront(hit)
		return hit.Value.(entry).data, true
	}
	out := preview(src)
	if e.max > 0 && cap(out) <= e.max {
		for e.used+cap(out) > e.max || e.lru.Len() >= 128 {
			v := e.lru.Remove(e.lru.Back()).(entry)
			e.used -= cap(v.data)
			delete(e.items, v.key)
		}
		e.used += cap(out)
		e.items[key] = e.lru.PushFront(entry{key, out})
	}
	return out, false
}
