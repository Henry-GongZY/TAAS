package fio

import "testing"

func TestChunkCacheLRU(t *testing.T) {
	c := newChunkCache(2)
	c.Put("a", []byte("1"))
	c.Put("b", []byte("2"))
	if _, ok := c.Get("a"); !ok { // a becomes most recent
		t.Fatal("a missing")
	}
	c.Put("c", []byte("3")) // evicts b
	if _, ok := c.Get("b"); ok {
		t.Fatal("b should be evicted")
	}
	if _, ok := c.Get("a"); !ok {
		t.Fatal("a should remain")
	}
	if c.Len() != 2 {
		t.Fatalf("len = %d", c.Len())
	}
}

func TestChunkCacheUpdateAndRemove(t *testing.T) {
	c := newChunkCache(2)
	c.Put("a", []byte("1"))
	c.Put("a", []byte("22"))
	if d, _ := c.Get("a"); string(d) != "22" {
		t.Fatalf("got %q", d)
	}
	c.Remove("a")
	if _, ok := c.Get("a"); ok {
		t.Fatal("a should be removed")
	}
}

func TestChunkCacheDisabled(t *testing.T) {
	c := newChunkCache(0)
	c.Put("a", []byte("1"))
	if _, ok := c.Get("a"); ok {
		t.Fatal("cache should be disabled")
	}
}
