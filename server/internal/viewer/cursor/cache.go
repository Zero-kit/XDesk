package cursor

import (
	"sync"

	"github.com/hashicorp/golang-lru/v2/simplelru"
	"xdesk/server/internal/stream"
)

type Image struct {
	PNG        string
	HotX, HotY int
}

const capacity = stream.CursorCacheSize

// Cache is a per-session LRU. Its zero value is ready for use.
type Cache struct {
	mu     sync.Mutex
	images *simplelru.LRU[string, Image]
}

func (c *Cache) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.images = nil
}

func (c *Cache) Put(hash string, img Image) {
	if hash == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.images == nil {
		c.images, _ = simplelru.NewLRU[string, Image](capacity, nil)
	}
	c.images.Add(hash, img)
}

func (c *Cache) Get(hash string) (Image, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.images == nil {
		return Image{}, false
	}
	return c.images.Get(hash)
}
