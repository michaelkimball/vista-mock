package config

import (
	"log"

	"github.com/fsnotify/fsnotify"
)

// WatchConfig watches path for writes/creates and calls Reload on each change.
// Runs until the watcher is closed or encounters a fatal error.
// Intended to be started as a goroutine.
func WatchConfig(path string, r *Registry) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		log.Printf("config: watcher init failed: %v", err)
		return
	}
	defer watcher.Close()

	if err := watcher.Add(path); err != nil {
		log.Printf("config: cannot watch %s: %v", path, err)
		return
	}
	log.Printf("config: watching %s for changes", path)

	for {
		select {
		case event, ok := <-watcher.Events:
			if !ok {
				return
			}
			// Write covers in-place edits; Create covers atomic replace (vim, etc.)
			if event.Has(fsnotify.Write) || event.Has(fsnotify.Create) {
				if err := r.Reload(path); err != nil {
					log.Printf("config: reload error: %v", err)
				}
			}
		case err, ok := <-watcher.Errors:
			if !ok {
				return
			}
			log.Printf("config: watcher error: %v", err)
		}
	}
}
