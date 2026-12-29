package main

import (
	"context"
	"time"
)

// Snapshots are owner-only suggestions. They are never agent catalog entries.
type catalogSnapshot struct {
	Key, Error string
	At         int64
	Rows       []suggestion
}

func (a *App) refresh(ctx context.Context) {
	tick := time.NewTicker(6 * time.Hour)
	defer tick.Stop()
	a.refreshCatalogs(ctx, false)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			a.refreshCatalogs(ctx, false)
		case <-a.discover:
			a.refreshCatalogs(ctx, true)
		}
	}
}

func (a *App) refreshCatalogs(ctx context.Context, missingOnly bool) {
	a.mu.Lock()
	var keys []Key
	for _, p := range a.Config.Providers {
		_, known := a.catalogs[p.ID]
		if !p.Enabled || missingOnly && known {
			continue
		}
		for _, k := range a.Config.Keys {
			if k.Provider == p.ID && k.Enabled && !a.Health["key/"+k.ID].Invalid && a.Health[group(k)].Until <= a.now().Unix() {
				keys = append(keys, k)
				break
			}
		}
	}
	a.mu.Unlock()
	for _, k := range keys {
		if ctx.Err() != nil {
			return
		}
		check, cancel := context.WithTimeout(ctx, 20*time.Second)
		_, err := a.syncCatalog(check, k.ID, false)
		cancel()
		if err == nil || ctx.Err() != nil {
			continue
		}
		a.mu.Lock()
		current := a.Config.key(k.ID)
		if current.Enabled && current.Provider == k.Provider && current.Secret == k.Secret && a.Config.provider(k.Provider).Enabled {
			snapshot := a.catalogs[k.Provider]
			if snapshot.Key == "" {
				snapshot.Key = k.ID
			}
			snapshot.Error = err.Error()
			a.catalogs[k.Provider] = snapshot
		}
		a.mu.Unlock()
	}
}
