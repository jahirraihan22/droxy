package config

import (
	"sync"

	"github.com/docker/docker/api/types"
)

var (
	cacheMu        sync.RWMutex
	containerCache = make(map[string]types.Container)
	imageCache     []string
)

// SetContainers replaces the container cache atomically.
func SetContainers(m map[string]types.Container) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	containerCache = m
}

// GetContainer returns a cached container by name.
func GetContainer(name string) (types.Container, bool) {
	cacheMu.RLock()
	defer cacheMu.RUnlock()
	c, ok := containerCache[name]
	return c, ok
}

// Containers returns a snapshot copy of the container cache.
func Containers() map[string]types.Container {
	cacheMu.RLock()
	defer cacheMu.RUnlock()
	out := make(map[string]types.Container, len(containerCache))
	for k, v := range containerCache {
		out[k] = v
	}
	return out
}

// SetImages replaces the image cache atomically.
func SetImages(imgs []string) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	imageCache = imgs
}

// HasImage reports whether the image reference is cached locally.
func HasImage(ref string) bool {
	cacheMu.RLock()
	defer cacheMu.RUnlock()
	for _, i := range imageCache {
		if i == ref {
			return true
		}
	}
	return false
}
