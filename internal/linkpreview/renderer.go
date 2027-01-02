package linkpreview

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"sync"
)

// ErrBusy means every render slot stayed taken until the caller's context ended.
var ErrBusy = errors.New("linkpreview: renderer busy")

// Renderer bounds the work unauthenticated requests can cause: at most maxConcurrent renders
// run at once, and finished images sit in an LRU cache capped at maxCacheBytes. The cache is
// keyed by the text drawn, never by a link token, so a reset link cannot be served from it
// (callers look the token up before asking for an image).
type Renderer struct {
	slots chan struct{}

	mu            sync.Mutex
	entries       map[resolved]*list.Element
	order         *list.List // front = most recently used
	cachedBytes   int
	maxCacheBytes int

	genericOnce sync.Once
	generic     []byte
	genericErr  error
}

type cacheEntry struct {
	key resolved
	png []byte
}

// NewRenderer returns a Renderer allowing maxConcurrent simultaneous renders and caching up to
// maxCacheBytes of PNGs.
func NewRenderer(maxConcurrent, maxCacheBytes int) *Renderer {
	if maxConcurrent < 1 {
		maxConcurrent = 1
	}
	return &Renderer{
		slots:         make(chan struct{}, maxConcurrent),
		entries:       make(map[resolved]*list.Element),
		order:         list.New(),
		maxCacheBytes: maxCacheBytes,
	}
}

// PNG returns the image for c, from cache when it can. It waits for a render slot until ctx
// ends and then returns ErrBusy.
func (r *Renderer) PNG(ctx context.Context, c Card) ([]byte, error) {
	rc := resolve(c)
	if rc == genericCard {
		return r.Generic()
	}
	if png, ok := r.lookup(rc); ok {
		return png, nil
	}
	select {
	case r.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, ErrBusy
	}
	defer func() { <-r.slots }()
	// Another request may have drawn the same card while this one waited.
	if png, ok := r.lookup(rc); ok {
		return png, nil
	}
	png, err := renderResolved(rc)
	if err != nil {
		return nil, fmt.Errorf("render link preview: %w", err)
	}
	r.store(rc, png)
	return png, nil
}

// Generic returns the plain Receipt Club card, drawn once and kept outside the LRU.
func (r *Renderer) Generic() ([]byte, error) {
	r.genericOnce.Do(func() {
		r.generic, r.genericErr = Render(Card{})
	})
	return r.generic, r.genericErr
}

func (r *Renderer) lookup(key resolved) ([]byte, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	el, ok := r.entries[key]
	if !ok {
		return nil, false
	}
	r.order.MoveToFront(el)
	return el.Value.(*cacheEntry).png, true
}

func (r *Renderer) store(key resolved, png []byte) {
	if len(png) > r.maxCacheBytes {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.entries[key]; ok {
		return
	}
	r.entries[key] = r.order.PushFront(&cacheEntry{key: key, png: png})
	r.cachedBytes += len(png)
	for r.cachedBytes > r.maxCacheBytes {
		oldest := r.order.Back()
		e := oldest.Value.(*cacheEntry)
		r.order.Remove(oldest)
		delete(r.entries, e.key)
		r.cachedBytes -= len(e.png)
	}
}
