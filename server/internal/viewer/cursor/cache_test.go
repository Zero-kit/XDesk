package cursor

import (
	"strconv"
	"testing"
)

func TestEvictionAndReset(t *testing.T) {
	var c Cache
	for i := range capacity {
		c.Put(strconv.Itoa(i), Image{HotX: i})
	}
	c.Get("0")
	c.Put("2", Image{HotX: 42})
	c.Put("extra", Image{})
	if _, ok := c.Get("1"); ok {
		t.Fatal("oldest item retained")
	}
	if _, ok := c.Get("0"); !ok {
		t.Fatal("active cursor evicted")
	}
	if img, _ := c.Get("2"); img.HotX != 42 {
		t.Fatal("replacement lost")
	}
	c.Reset()
	if _, ok := c.Get("extra"); ok {
		t.Fatal("reset retained cursor")
	}
}
