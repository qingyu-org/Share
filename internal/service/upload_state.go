package service

import (
	"sync"
	"time"
)

// UploadCoordinator tracks in-flight chunk requests, cancellation markers and
// completion ownership for this single-process deployment.
type UploadCoordinator struct {
	mu             sync.Mutex
	active         map[string]int
	cancelling     map[string]time.Time
	finalizing     map[string]bool
	completions    map[string]bool
	activeRequests int
}

func NewUploadCoordinator() *UploadCoordinator {
	return &UploadCoordinator{
		active:      map[string]int{},
		cancelling:  map[string]time.Time{},
		finalizing:  map[string]bool{},
		completions: map[string]bool{},
	}
}

func (c *UploadCoordinator) pruneLocked() {
	now := time.Now()
	for id, at := range c.cancelling {
		if now.Sub(at) > 24*time.Hour {
			delete(c.cancelling, id)
		}
	}
}

func (c *UploadCoordinator) MarkCancelling(id string) {
	c.mu.Lock()
	c.pruneLocked()
	c.cancelling[id] = time.Now()
	c.mu.Unlock()
}

func (c *UploadCoordinator) IsCancelling(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneLocked()
	_, ok := c.cancelling[id]
	return ok
}

func (c *UploadCoordinator) ClearCancelling(id string) {
	c.mu.Lock()
	delete(c.cancelling, id)
	c.mu.Unlock()
}

func (c *UploadCoordinator) BeginChunkUpload(id string) {
	c.mu.Lock()
	c.active[id]++
	c.mu.Unlock()
}

func (c *UploadCoordinator) EndChunkUpload(id string) {
	c.mu.Lock()
	if c.active[id] <= 1 {
		delete(c.active, id)
	} else {
		c.active[id]--
	}
	c.mu.Unlock()
}

func (c *UploadCoordinator) HasActiveChunkUploads(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.active[id] > 0
}

func (c *UploadCoordinator) ClaimCancelFinalization(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.finalizing[id] {
		return false
	}
	c.finalizing[id] = true
	return true
}

func (c *UploadCoordinator) ReleaseCancelFinalization(id string) {
	c.mu.Lock()
	delete(c.finalizing, id)
	c.mu.Unlock()
}

func (c *UploadCoordinator) IsCompletionActive(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.completions[id]
}

func (c *UploadCoordinator) ClaimCompletion(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.completions[id] {
		return false
	}
	c.completions[id] = true
	return true
}

func (c *UploadCoordinator) ReleaseCompletion(id string) {
	c.mu.Lock()
	delete(c.completions, id)
	c.mu.Unlock()
}

func (c *UploadCoordinator) TryBeginChunkRequest(limit int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if limit > 0 && c.activeRequests >= limit {
		return false
	}
	c.activeRequests++
	return true
}

func (c *UploadCoordinator) EndChunkRequest() {
	c.mu.Lock()
	if c.activeRequests > 0 {
		c.activeRequests--
	}
	c.mu.Unlock()
}
