package main

import (
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

//go:embed web/*
var assets embed.FS

func (a *App) admin() http.Handler {
	mux := http.NewServeMux()
	files, _ := fs.Sub(assets, "web")
	mux.Handle("/", http.FileServer(http.FS(files)))
	mux.HandleFunc("/admin/", func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(a.owner), []byte(bearer(r))) != 1 {
			problem(w, 401, "invalid owner key")
			return
		}
		if r.Method == "POST" && r.URL.Path == "/admin/credentials/import" {
			a.importCredentials(w, r)
			return
		}
		if r.Method == "GET" && r.URL.Path == "/admin/catalogs" {
			a.mu.Lock()
			snapshots := maps.Clone(a.catalogs)
			a.mu.Unlock()
			send(w, 200, snapshots)
			return
		}
		if r.Method == "POST" && r.URL.Path == "/admin/balance" {
			lines, err := a.balance(r.Context(), r.URL.Query().Get("key"))
			if err != nil {
				problem(w, 502, err.Error())
				return
			}
			send(w, 200, lines)
			return
		}
		if r.Method == "POST" && r.URL.Path == "/admin/sync" {
			data, err := a.syncCatalog(r.Context(), r.URL.Query().Get("key"), r.URL.Query().Get("test") == "1")
			if err != nil {
				problem(w, 502, err.Error())
				return
			}
			send(w, 200, data)
			return
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "POST /admin/credentials/export":
			a.exportCredentials(w, r.URL.Query().Get("provider"))
		case "GET /admin/state":
			c := a.Config
			c.Keys = slices.Clone(c.Keys)
			for i := range c.Keys {
				c.Keys[i].Secret = ""
			}
			send(w, 200, map[string]any{"Version": version, "Config": c, "Revision": a.Revision, "Health": a.Health, "Logs": a.Logs, "Spent": a.Spent, "Failed": a.failed})
		case "GET /admin/export":
			u := a.Config.agent(r.URL.Query().Get("agent"))
			if u.ID == "" {
				problem(w, 404, "unknown agent")
				return
			}
			send(w, 200, a.exports(u))
		case "PUT /admin/config":
			var in struct {
				Config   Config
				Revision int64
			}
			d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20))
			d.DisallowUnknownFields()
			if d.Decode(&in) != nil || d.Decode(new(any)) != io.EOF {
				problem(w, 400, "invalid configuration")
				return
			}
			if in.Revision != a.Revision {
				problem(w, 409, "configuration changed, refresh and retry")
				return
			}
			issued, err := a.configure(in.Config)
			if err != nil {
				problem(w, 400, err.Error())
				return
			}
			send(w, 200, issued)
		case "POST /admin/resolve":
			var in struct {
				ID   string
				Cost *float64
			}
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&in) == nil && in.Cost != nil && *in.Cost >= 0 {
				for i, e := range a.Logs {
					if e.ID == in.ID && e.Status == "unresolved" {
						a.settle(&a.Logs[i], *in.Cost, "reconciled")
						if a.save() != nil {
							problem(w, 503, "storage unavailable")
							return
						}
						send(w, 200, true)
						return
					}
				}
			}
			problem(w, 400, "expected an unresolved event and a nonnegative cost")
		default:
			problem(w, 404, "unknown operation")
		}
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		mux.ServeHTTP(w, r)
	})
}

func (a *App) configure(c Config) (map[string]string, error) {
	if a.failed {
		return nil, errors.New("storage unavailable")
	}
	rotated := map[string]bool{}
	for i, k := range c.Keys {
		old := a.Config.key(k.ID)
		if k.Secret == "" {
			if old.Provider != k.Provider || a.Config.provider(k.Provider).URL != c.provider(k.Provider).URL {
				return nil, errors.New("re-enter credentials when changing provider or URL")
			}
			c.Keys[i].Secret = old.Secret
		} else {
			rotated[k.ID] = true
		}
	}
	for i, m := range c.Models {
		prev := a.Config.model(m.ID)
		changed := m.Provider != prev.Provider || m.Upstream != prev.Upstream || m.Tier != prev.Tier || c.provider(m.Provider).URL != a.Config.provider(prev.Provider).URL
		if m.Manual {
			if changed || !prev.Manual || m.Price != prev.Price || m.Blocked != prev.Blocked || m.Until != prev.Until {
				m.Price.At = a.now().Unix()
				m.Price.Source = "owner"
			}
		} else if changed || prev.Manual {
			m.Price = Price{}
			m.Blocked = "Sync required"
			m.Enabled = false
			// Seed new listings from a verified snapshot, never a client-supplied price.
			snapshot := a.catalogs[m.Provider]
			if prev.ID == "" && snapshot.Error == "" && c.provider(m.Provider) == a.Config.provider(m.Provider) && !rotated[snapshot.Key] && c.key(snapshot.Key).Enabled {
				for _, row := range snapshot.Rows {
					if row.ID == m.Upstream && row.Rate != nil && a.now().Unix()-row.Rate.At < 86400 {
						m.Price = *row.Rate
						if m.priced() {
							m.Blocked = ""
						}
						break
					}
				}
			}
		} else {
			m.Price = prev.Price
			m.Blocked = prev.Blocked
		}
		c.Models[i] = m
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	hashes := map[string]string{}
	issued := map[string]string{}
	for _, u := range c.Agents {
		h := a.Hashes[u.ID]
		if h == "" && u.Enabled {
			key := "dr_sk_" + token()
			h = digest(key)
			issued[u.ID] = key
		}
		if u.Enabled {
			hashes[u.ID] = h
		}
	}
	for id, p := range a.Pins {
		m, old := c.model(p.Target), a.Config.model(p.Target)
		if m.Upstream != old.Upstream || m.Provider != old.Provider || rotated[p.Key] || c.key(p.Key).ID == "" {
			delete(a.Pins, id)
		}
	}
	for id := range rotated {
		delete(a.Health, "key/"+id)
	}
	for id, snapshot := range a.catalogs {
		k := c.key(snapshot.Key)
		if !k.Enabled || k.Provider != id || rotated[k.ID] || c.provider(id) != a.Config.provider(id) {
			delete(a.catalogs, id)
		}
	}
	a.Config = c
	a.Hashes = hashes
	a.Revision++
	if a.save() != nil {
		return nil, errors.New("storage unavailable")
	}
	select {
	case a.discover <- struct{}{}:
	default:
	}
	return issued, nil
}

type listing struct {
	ID          string `json:"id"`
	Context     int    `json:"context_length"`
	TopProvider struct {
		MaxCompletionTokens int `json:"max_completion_tokens"`
	} `json:"top_provider"`
	Architecture struct {
		Input []string `json:"input_modalities"`
	} `json:"architecture"`
	Parameters []string       `json:"supported_parameters"`
	Pricing    map[string]any `json:"pricing"`
}
type suggestion struct {
	ID            string
	Context       int
	Output        int
	Tools, Vision bool
	Rate          *Price
}

func (m listing) outputLimit() int {
	limit := m.TopProvider.MaxCompletionTokens
	if limit <= 0 {
		// Suggest an editable cap only when the context window is known.
		if m.Context <= 0 {
			return 0
		}
		limit = 8192
	}
	if m.Context > 0 {
		return min(limit, m.Context)
	}
	return limit
}

func priceOf(m listing, p Provider, now int64) *Price {
	// Only the OpenRouter pricing schema has verified per-token USD units.
	if p.Kind != "OpenRouter" {
		return nil
	}
	read := func(key string) (float64, bool) {
		s, ok := m.Pricing[key].(string)
		if !ok {
			if n, is := m.Pricing[key].(float64); is {
				return n * 1e6, n >= 0 && n <= 1
			}
			return 0, false
		}
		v, err := strconv.ParseFloat(s, 64)
		return v * 1e6, err == nil && v >= 0 && v <= 1
	}
	in, iok := read("prompt")
	out, ook := read("completion")
	if !iok || !ook {
		return nil
	}
	cached := in
	if m.Pricing["input_cache_read"] != nil {
		var ok bool
		cached, ok = read("input_cache_read")
		if !ok {
			return nil
		}
	}
	for _, name := range []string{"request", "input_cache_write", "internal_reasoning"} {
		if m.Pricing[name] != nil {
			v, ok := read(name)
			if !ok || v > 0 {
				return nil
			}
		}
	}
	if in == 0 && out == 0 && !strings.HasSuffix(m.ID, ":free") && m.ID != "openrouter/free" {
		return nil
	}
	return &Price{in, cached, out, "OpenRouter", now}
}
func (a *App) syncCatalog(ctx context.Context, key string, test bool) ([]suggestion, error) {
	a.mu.Lock()
	k := a.Config.key(key)
	p := a.Config.provider(k.Provider)
	a.mu.Unlock()
	if !k.Enabled || !p.Enabled {
		return nil, errors.New("enable the key and provider first")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(p.URL, "/")+"/models", nil)
	if err != nil {
		return nil, errors.New("invalid provider URL")
	}
	req.Header.Set("Authorization", "Bearer "+k.Secret)
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, errors.New("catalog connection failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return nil, errors.New("catalog access denied, check key permissions")
	}
	if resp.StatusCode != 200 {
		return nil, errors.New("catalog HTTP " + strconv.Itoa(resp.StatusCode) + ", register models manually")
	}
	var data struct {
		Data []listing `json:"data"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&data) != nil || data.Data == nil {
		return nil, errors.New("endpoint responded but model format is unsupported")
	}
	out := []suggestion{}
	rates := map[string]*Price{}
	for _, v := range data.Data {
		if !validID(v.ID) {
			continue
		}
		if _, duplicate := rates[v.ID]; duplicate {
			return nil, errors.New("duplicate model ID in provider catalog")
		}
		rate := priceOf(v, p, a.now().Unix())
		rates[v.ID] = rate
		out = append(out, suggestion{
			ID: v.ID, Context: v.Context, Output: v.outputLimit(),
			Tools: slices.Contains(v.Parameters, "tools"), Vision: slices.Contains(v.Architecture.Input, "image"), Rate: rate,
		})
	}
	if test {
		return out, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	current := a.Config.key(k.ID)
	if p != a.Config.provider(p.ID) || !current.Enabled || current.Provider != p.ID || current.Secret != k.Secret {
		return nil, errors.New("provider changed, retry")
	}
	a.catalogs[p.ID] = catalogSnapshot{Key: k.ID, At: a.now().Unix(), Rows: out}
	if p.Kind != "OpenRouter" {
		return out, nil
	}
	changed := false
	for i, m := range a.Config.Models {
		if m.Provider != p.ID {
			continue
		}
		r, found := rates[m.Upstream]
		if m.Manual {
			if m.Tier == "free" && p.Kind == "OpenRouter" && (!found || r == nil || r.Input+r.Output+r.Cached > 0) {
				m.Blocked = "Review changed free listing"
				m.Enabled = false
			} else {
				continue
			}
		} else {
			if r == nil {
				m.Blocked = "No verified rate"
				m.Enabled = false
			} else {
				m.Price = *r
				m.Blocked = ""
				if !m.priced() {
					m.Blocked = "Rate changed, review tier"
					m.Enabled = false
				}
			}
		}
		changed = true
		a.Config.Models[i] = m
	}
	if changed {
		a.Revision++
		if a.save() != nil {
			return nil, errors.New("storage unavailable")
		}
	}
	return out, nil
}
