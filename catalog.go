package main

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

func has(list []string, id string) bool { return len(list) == 0 || slices.Contains(list, id) }
func validID(id string) bool {
	return id != "" && len(id) <= 256 && !strings.ContainsAny(id, ", \t\n\r\x00") && id != "__proto__"
}
func direct(p Provider, m Model) string { return p.ID + "/" + m.Upstream }
func validTier(id, tier string) bool {
	return (!strings.HasSuffix(id, ":free") || tier == "free") && (!strings.HasSuffix(id, ":paid") || tier == "paid")
}
func (c Config) provider(id string) Provider {
	for _, p := range c.Providers {
		if p.ID == id {
			return p
		}
	}
	return Provider{}
}
func (c Config) agent(id string) Agent {
	for _, u := range c.Agents {
		if u.ID == id {
			return u
		}
	}
	return Agent{}
}
func (c Config) key(id string) Key {
	for _, k := range c.Keys {
		if k.ID == id {
			return k
		}
	}
	return Key{}
}
func (c Config) model(id string) Model {
	for _, m := range c.Models {
		if m.ID == id {
			return m
		}
	}
	return Model{}
}
func (c Config) validate() error {
	seen := map[string]bool{}
	unique := func(kind, id string) bool {
		key := kind + " " + id
		if !validID(id) || seen[key] {
			return false
		}
		seen[key] = true
		return true
	}
	for _, p := range c.Providers {
		u, err := url.Parse(p.URL)
		if !unique("provider", p.ID) || strings.Contains(p.ID, "/") || err != nil || u.Scheme != "https" || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return errors.New("use a unique provider ID and an HTTPS base URL without credentials or query")
		}
	}
	for _, k := range c.Keys {
		if !unique("key", k.ID) || c.provider(k.Provider).ID == "" || k.Secret == "" || (!k.Free && !k.Paid) {
			return errors.New("each key needs a unique ID, provider, secret and allowed tier")
		}
	}
	for _, m := range c.Models {
		p := c.provider(m.Provider)
		if p.ID == "" || !validID(m.Upstream) || !unique("name", m.ID) || !unique("name", direct(p, m)) || !validTier(m.ID, m.Tier) || !validTier(direct(p, m), m.Tier) {
			return fmt.Errorf("invalid or duplicate model, upstream ID or tier suffix for %q", m.ID)
		}
		if m.Tier != "free" && m.Tier != "paid" {
			return errors.New("choose free or paid")
		}
		if m.Context <= 0 || m.Context > 100000000 {
			return fmt.Errorf("%s requires a context window between 1 and 100000000 tokens", m.ID)
		}
		if m.Output <= 0 || m.Output > m.Context {
			return fmt.Errorf("%s requires an output limit between 1 and %d tokens", m.ID, m.Context)
		}
		if !m.Chat && !m.Responses {
			return fmt.Errorf("select Chat or Responses for %s", m.ID)
		}
		if err := m.validateBands(); err != nil {
			return err
		}
		if m.Price.Input < 0 || m.Price.Output < 0 || m.Price.Cached < 0 || max(m.Price.Input, m.Price.Output, m.Price.Cached) > 1e6 {
			return errors.New("invalid rate")
		}
		if m.Enabled && m.Blocked == "" && !m.priced() {
			return fmt.Errorf("verify the tier and rates for %s", m.ID)
		}
		if p.Kind == "OpenRouter" && m.Tier == "free" && !strings.HasSuffix(m.Upstream, ":free") && m.Upstream != "openrouter/free" {
			return errors.New("select an explicit OpenRouter free variant")
		}
	}
	for _, r := range c.Routes {
		if !unique("name", r.ID) || len(r.Models) == 0 {
			return errors.New("routes need a unique public name and ordered models")
		}
		for _, id := range r.Models {
			m := c.model(id)
			if m.ID == "" || !validTier(r.ID, m.Tier) {
				return fmt.Errorf("unknown or conflicting tier for route target %s", id)
			}
		}
	}
	for _, u := range c.Agents {
		if !unique("agent", u.ID) || !slices.Contains([]string{"free-only", "free-first", "paid-only"}, u.Policy) || u.Wait < 0 || u.Wait > 60 || min(u.RPM, u.TPM, u.Concurrent, u.Output) < 0 {
			return errors.New("invalid agent, policy or limits")
		}
		if u.Policy != "free-only" && (u.Daily <= 0 || u.Monthly <= 0) {
			return errors.New("paid access requires positive daily and monthly budgets")
		}
		for _, id := range u.Providers {
			if c.provider(id).ID == "" {
				return fmt.Errorf("unknown provider %s", id)
			}
		}
		for _, id := range u.Models {
			if c.model(id).ID == "" {
				return fmt.Errorf("unknown agent model %s", id)
			}
		}
		if u.Default != "" && !seen["name "+u.Default] {
			return errors.New("unknown default route")
		}
	}
	return nil
}
func (m Model) priced() bool {
	r := m.Price
	if r.Source == "" || r.At <= 0 {
		return false
	}
	if m.Tier == "free" {
		return r.Input == 0 && r.Output == 0 && r.Cached == 0
	}
	return r.Input > 0 && r.Output > 0
}
func (m Model) available(now int64) bool {
	return m.Enabled && m.Blocked == "" && m.priced() && (m.Until == 0 || now < m.Until) && (m.Manual || now-m.Price.At < 86400)
}
func group(k Key) string {
	if k.Group == "" {
		return "key/" + k.ID
	}
	return "group/" + k.Provider + "/" + k.Group
}

type choice struct {
	Decision string
	M        Model
	P        Provider
	K        Key
}

func (a *App) catalog(u Agent) map[string][]choice {
	return a.catalogFor(u, request{})
}

func (a *App) catalogFor(u Agent, q request) map[string][]choice {
	out := map[string][]choice{}
	if !u.Enabled {
		return out
	}
	for _, m := range a.Config.Models {
		p := a.Config.provider(m.Provider)
		if !p.Enabled || !m.available(a.now().Unix()) || !has(u.Models, m.ID) || !has(u.Providers, p.ID) {
			continue
		}
		paid := m.Tier == "paid"
		if paid && (!a.Config.AllowPaid || u.Policy == "free-only") || !paid && u.Policy == "paid-only" {
			continue
		}
		for _, k := range a.Config.Keys {
			if k.Provider != p.ID || !k.Enabled || a.Health["key/"+k.ID].Invalid || !has(k.Models, m.Upstream) || paid && !k.Paid || !paid && !k.Free {
				continue
			}
			v := choice{M: m, P: p, K: k}
			for _, id := range []string{m.ID, direct(p, m)} {
				out[id] = append(out[id], v)
			}
		}
	}
	for _, r := range a.Config.Routes {
		ids := r.Models
		decision := ""
		if r.Smart && q.name == r.ID {
			decision = "Smart · routine"
			if q.previous != "" {
				decision = "Pinned continuation"
			} else if reason := q.complexity(); reason != "" {
				decision = "Smart · " + reason
				ids = slices.Clone(ids)
				slices.Reverse(ids)
			}
		}
		for _, tier := range []string{"free", "paid"} {
			for _, id := range ids {
				for _, v := range out[id] {
					if v.M.Tier == tier {
						v.Decision = decision
						out[r.ID] = append(out[r.ID], v)
					}
				}
			}
		}
	}
	return out
}
func (a *App) exports(u Agent) map[string]any {
	models := map[string]any{}
	for id, choices := range a.catalog(u) {
		m := choices[0].M
		for _, v := range choices[1:] {
			m.Context = min(m.Context, v.M.Context)
			m.Output = min(m.Output, v.M.Output)
			m.Tools = m.Tools && v.M.Tools
		}
		if !slices.ContainsFunc(choices, func(c choice) bool { return c.M.Chat }) {
			continue
		}
		models[id] = map[string]any{"name": id, "limit": map[string]int{"context": m.Context, "output": m.Output}, "capabilities": map[string]bool{"tools": m.Tools}}
	}
	return map[string]any{"providers": map[string]any{"drouter": map[string]any{
		"name": "Drouter", "env": []string{"DROUTER_API_KEY"}, "package": "@opencode/ai/providers/openai-compatible",
		"settings": map[string]string{"baseURL": "http://127.0.0.1:8080/v1"}, "models": models}}}
}
func periods(agent string, at int64) (string, string) {
	t := time.Unix(at, 0).UTC()
	return agent + " " + t.Format("2006-01-02"), agent + " " + t.Format("2006-01")
}
