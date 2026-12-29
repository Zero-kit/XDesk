package cursor

import (
	"slices"
	"sync"
)

type Image struct {
	PNG        string
	HotX, HotY int
}

const capacity = 64

// Cache is a per-session LRU. Its zero value is ready for use.
type Cache struct {
	mu     sync.Mutex
	images map[string]Image
	order  []string
}

func (c *Cache) Reset() { c.mu.Lock(); defer c.mu.Unlock(); c.images = nil; c.order = nil }

func (c *Cache) touch(hash string) {
	if i := slices.Index(c.order, hash); i >= 0 {
		c.order = slices.Delete(c.order, i, i+1)
	}
	c.order = append(c.order, hash)
}
func (c *Cache) Put(hash string, img Image) {
	if hash == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.images == nil {
		c.images = make(map[string]Image, capacity)
	}
	if _, exists := c.images[hash]; !exists && len(c.order) >= capacity {
		delete(c.images, c.order[0])
		c.order = slices.Delete(c.order, 0, 1)
	}
	c.images[hash] = img
	c.touch(hash)
}
func (c *Cache) Get(hash string) (Image, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	img, ok := c.images[hash]
	if ok {
		c.touch(hash)
	}
	return img, ok
}
