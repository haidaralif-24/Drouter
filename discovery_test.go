package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestAutomaticDiscovery(t *testing.T) {
	a, keys, owner := setup(t)
	c := fixtures()
	c.Providers = append(c.Providers, Provider{ID: "DS", Kind: "DeepSeek", URL: "https://second.invalid", Enabled: true})
	c.Keys = append(c.Keys, Key{ID: "ds", Provider: "DS", Secret: "ds-secret", Enabled: true, Paid: true})
	if _, err := a.configure(c); err != nil {
		t.Fatal(err)
	}
	a.Health["key/a"] = Health{Invalid: true}
	calls := 0
	fail := false
	a.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "GET" || !strings.HasSuffix(r.URL.Path, "/models") {
			t.Fatal("unexpected endpoint")
		}
		if fail {
			return reply(503, "secret-one")
		}
		if r.URL.Host == "second.invalid" {
			return reply(200, `{"data":[{"id":"second","pricing":{"prompt":0,"completion":0}}]}`)
		}
		if r.Header.Get("Authorization") != "Bearer secret-two" {
			t.Fatal("did not skip invalid key")
		}
		return reply(200, `{"data":[{"id":"deepseek/flash:free","pricing":{"prompt":"0","completion":"0"}},{"id":"new:free","context_length":2048,"architecture":{"input_modalities":["text","image"]},"supported_parameters":["tools"],"pricing":{"prompt":"0","completion":"0"}}]}`)
	})
	a.refreshCatalogs(context.Background(), false)
	a.refreshCatalogs(context.Background(), true)
	if calls != 2 || len(a.Config.Models) != 2 || !a.Config.Models[0].Enabled {
		t.Fatal("expected one check per provider and no new publications")
	}
	path := "/admin/catalogs"
	if call(a.admin(), "GET", path, keys["dev"], "").Code != 401 {
		t.Fatal("agent read suggestions")
	}
	w := call(a.admin(), "GET", path, owner, "")
	var snapshots map[string]catalogSnapshot
	if w.Code != 200 || strings.Contains(w.Body.String(), "secret") || json.Unmarshal(w.Body.Bytes(), &snapshots) != nil {
		t.Fatal("unsafe or unavailable catalogs")
	}
	got := snapshots["OR"]
	if got.Key != "b" || len(got.Rows) != 2 || !got.Rows[1].Vision || !got.Rows[1].Tools || got.Rows[1].Rate == nil || snapshots["DS"].Rows[0].Rate != nil {
		t.Fatal("missing or unverified metadata")
	}
	if strings.Contains(call(a.api(), "GET", "/v1/models", keys["dev"], "").Body.String(), "new:free") {
		t.Fatal("unreviewed model leaked")
	}
	c = a.Config
	c.Keys = slices.Clone(c.Keys)
	c.Models = slices.Clone(c.Models)
	for i := range c.Keys {
		c.Keys[i].Secret = ""
	}
	m := c.Models[0]
	m.ID = "New-OR:free"
	m.Upstream = "new:free"
	m.Manual = false
	m.Price = Price{Input: 88}
	c.Models = append(c.Models, m)
	if _, err := a.configure(c); err != nil {
		t.Fatal(err)
	}
	if saved := a.Config.model(m.ID); saved.Enabled || saved.Price.Source != "OpenRouter" || saved.Price.Input != 0 || saved.Blocked != "" {
		t.Fatal("new model must be disabled and use the verified catalog rate")
	}
	fail = true
	a.refreshCatalogs(context.Background(), false)
	if a.catalogs["OR"].Error == "" || len(a.catalogs["OR"].Rows) != 2 || !a.Config.Models[0].Enabled {
		t.Fatal("failure lost cached data")
	}
	c.Keys = slices.Clone(c.Keys)
	for i := range c.Keys {
		c.Keys[i].Secret = ""
	}
	c.Keys[1].Secret = "new"
	if _, err := a.configure(c); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.catalogs["OR"]; ok {
		t.Fatal("rotated key retained old catalog")
	}
}

func TestDiscoveryRejectsConflictAndStaleKey(t *testing.T) {
	a, _, _ := setup(t)
	a.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		return reply(200, `{"data":[{"id":"ambiguous"},{"id":"ambiguous"}]}`)
	})
	if _, err := a.syncCatalog(context.Background(), "a", false); err == nil {
		t.Fatal("accepted ambiguous catalog")
	}
	a.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		a.mu.Lock()
		a.Config.Keys[0].Enabled = false
		a.mu.Unlock()
		return reply(200, `{"data":[{"id":"stale"}]}`)
	})
	if _, err := a.syncCatalog(context.Background(), "a", false); err == nil || len(a.catalogs) > 0 {
		t.Fatal("accepted disabled key response")
	}
}
