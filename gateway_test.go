package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func reply(code int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}
func call(handler http.Handler, method, path, key, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+key)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}
func encode(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

const chat = "/v1/chat/completions"
const responses = "/v1/responses"
const freeID = "Flash-OpenRouter:free"
const paidID = "Flash-OpenRouter:paid"
const okBody = `{"id":"resp1","model":"private","usage":{"input_tokens":40,"output_tokens":10,"cost":0.003}}`

func req(id string) string { return encode(map[string]any{"model": id, "messages": []any{"hello"}}) }
func fixtures() Config {
	m := Model{ID: freeID, Provider: "OR", Upstream: "deepseek/flash:free", Tier: "free", Manual: true, Enabled: true, Chat: true, Responses: true, Tools: true, Stream: true, Context: 10000, Output: 1000}
	paid := m
	paid.ID = paidID
	paid.Upstream = "deepseek/flash"
	paid.Tier = "paid"
	paid.Price = Price{Input: 1, Cached: 0.1, Output: 2}
	return Config{AllowPaid: true, Providers: []Provider{{"OR", "OpenRouter", "OpenRouter", "https://example.invalid/v1", true}},
		Keys:   []Key{{ID: "a", Secret: "secret-one", Enabled: true, Provider: "OR", Free: true}, {ID: "b", Secret: "secret-two", Enabled: true, Provider: "OR", Free: true}, {ID: "p", Secret: "secret-paid", Enabled: true, Provider: "OR", Paid: true}},
		Models: []Model{m, paid}, Routes: []Route{{ID: "Auto", Models: []string{paidID, freeID}}, {ID: "Coding:free", Models: []string{freeID}}},
		Agents: []Agent{{ID: "bot", Enabled: true, Policy: "free-only"}, {ID: "dev", Enabled: true, Policy: "free-first", Daily: 0.02, Monthly: 1}}}
}
func setup(t *testing.T) (*App, map[string]string, string) {
	t.Helper()
	owner := token()
	a, err := openApp("", token(), owner)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := a.configure(fixtures())
	if err != nil {
		t.Fatal(err)
	}
	a.client.Transport = transport(func(r *http.Request) (*http.Response, error) { t.Fatal("unexpected upstream request"); return nil, nil })
	return a, keys, owner
}
func TestDiscoveryAuthorizationAndAdmin(t *testing.T) {
	a, keys, owner := setup(t)
	api, admin := a.api(), a.admin()
	check := func(w *httptest.ResponseRecorder, code int) *httptest.ResponseRecorder {
		t.Helper()
		if w.Code != code {
			t.Fatalf("want %d, got %d %s", code, w.Code, w.Body)
		}
		return w
	}
	check(call(admin, "GET", "/", "", ""), 200)
	check(call(admin, "GET", "/admin/state", keys["bot"], ""), 401)
	check(call(api, "GET", "/admin/state", owner, ""), 404)
	check(call(api, "GET", "/health", "", ""), 200)
	check(call(api, "GET", "/v1/models", owner, ""), 401)
	catalog := check(call(api, "GET", "/v1/models", keys["bot"], ""), 200).Body.String()
	if strings.Contains(catalog, paidID) || strings.Count(catalog, freeID) != 1 || !strings.Contains(catalog, "Coding:free") {
		t.Fatal(catalog)
	}
	if !strings.Contains(call(api, "GET", "/v1/models", keys["dev"], "").Body.String(), paidID) {
		t.Fatal("missing paid model")
	}
	for _, id := range []string{paidID, "OR/deepseek/flash", "secret", "Coding:paid"} {
		check(call(api, "POST", chat, keys["bot"], req(id)), 403)
	}
	state := check(call(admin, "GET", "/admin/state", owner, ""), 200).Body.String()
	export := check(call(admin, "GET", "/admin/export?agent=bot", owner, ""), 200).Body.String()
	if strings.Contains(state, "secret-one") || strings.Contains(state, keys["dev"]) || strings.Contains(export, paidID) || !strings.Contains(export, freeID) {
		t.Fatal("unsafe admin output")
	}
	var in struct {
		Config   Config
		Revision int64
	}
	if err := json.Unmarshal([]byte(state), &in); err != nil {
		t.Fatal(err)
	}
	in.Config.Providers[0].URL = "https://elsewhere.invalid"
	check(call(admin, "PUT", "/admin/config", owner, encode(in)), 400)
	in.Config.Providers[0].URL = fixtures().Providers[0].URL
	in.Config.Agents[0].Enabled = false
	check(call(admin, "PUT", "/admin/config", owner, encode(in)), 200)
	check(call(admin, "PUT", "/admin/config", owner, encode(in)), 409)
	check(call(api, "GET", "/v1/models", keys["bot"], ""), 401)
	check(call(api, "POST", chat, keys["bot"], req(freeID)), 401)
}
func TestProviderKeyTiers(t *testing.T) {
	a, keys, _ := setup(t)
	c := fixtures()
	c.Agents[1].Daily = 1
	c.Providers = append(c.Providers, Provider{ID: "other", URL: "https://other.invalid", Enabled: true})
	c.Keys = append(c.Keys,
		Key{ID: "other-key", Provider: "other", Secret: "other", Enabled: true, Free: true, Paid: true},
		Key{ID: "p2", Provider: "OR", Secret: "second-paid", Enabled: true, Paid: true})
	if _, err := a.configure(c); err != nil {
		t.Fatal(err)
	}
	var used []string
	a.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		used = append(used, r.Header.Get("Authorization"))
		return reply(200, `{"usage":{"input_tokens":40,"output_tokens":10,"cost":0}}`)
	})
	api := a.api()
	if w := call(api, "POST", chat, keys["bot"], req(paidID)); w.Code != 403 {
		t.Fatalf("paid request from free-only agent returned %d", w.Code)
	}
	for _, id := range []string{paidID, freeID, paidID, freeID, paidID, freeID} {
		if w := call(api, "POST", chat, keys["dev"], req(id)); w.Code != 200 {
			t.Fatalf("%s returned %d: %s", id, w.Code, w.Body)
		}
	}
	if strings.Join(used, ",") != "Bearer secret-paid,Bearer secret-one,Bearer second-paid,Bearer secret-two,Bearer secret-paid,Bearer secret-one" {
		t.Fatalf("unexpected provider or tier rotation: %v", used)
	}
}
func TestRejectAmbiguousConfig(t *testing.T) {
	for _, change := range []func(*Config){
		func(c *Config) { c.Routes[0].ID = freeID },
		func(c *Config) { c.Keys[0].Free = false },
		func(c *Config) { c.Routes[1].Models = []string{paidID} },
		func(c *Config) { c.Models[1].Upstream = c.Models[0].Upstream },
		func(c *Config) { c.Agents[1].Daily = 0 },
		func(c *Config) { c.Models[1].Price.Input = 0 },
	} {
		a, _, _ := setup(t)
		c := fixtures()
		change(&c)
		if _, err := a.configure(c); err == nil {
			t.Fatal("accepted invalid configuration")
		}
	}
}
func TestRotationAndFreeIsolation(t *testing.T) {
	a, keys, _ := setup(t)
	api := a.api()
	var got []string
	a.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		got = append(got, r.Header.Get("Authorization"))
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), "deepseek/flash:free") || r.Header.Get("Authorization") == "Bearer secret-paid" {
			t.Fatal("wrong listing")
		}
		if len(got) > 2 {
			return reply(429, "{}")
		}
		return reply(200, `{"model":"private","choices":[]}`)
	})
	for i := 0; i < 2; i++ {
		w := call(api, "POST", chat, keys["dev"], req("Coding:free"))
		if w.Code != 200 || !strings.Contains(w.Body.String(), "Coding:free") {
			t.Fatal(w.Body)
		}
	}
	if got[0] == got[1] {
		t.Fatal("rotation failed")
	}
	w := call(api, "POST", chat, keys["dev"], req(freeID))
	if w.Code != 429 || len(got) != 4 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("%d %v", w.Code, got)
	}
}
func TestSharedCooldownAndPaidFallback(t *testing.T) {
	a, keys, _ := setup(t)
	for i := 0; i < 2; i++ {
		a.Config.Keys[i].Group = "shared"
	}
	calls := 0
	a.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return reply(429, "limited")
		}
		if r.Header.Get("Authorization") != "Bearer secret-paid" {
			t.Fatal("shared quota bypassed")
		}
		return reply(200, okBody)
	})
	if w := call(a.api(), "POST", chat, keys["dev"], req("Auto")); w.Code != 200 || calls != 2 {
		t.Fatalf("%d %d", w.Code, calls)
	}
	day, _ := periods("dev", time.Now().Unix())
	if a.Spent[day] < 0.00299 || a.Spent[day] > 0.00301 {
		t.Fatal(a.Spent)
	}
	a.Config.AllowPaid = false
	if call(a.api(), "POST", chat, keys["dev"], req(paidID)).Code != 403 {
		t.Fatal("switch bypass")
	}
}
func TestToolsAndStatefulPinning(t *testing.T) {
	a, keys, _ := setup(t)
	var seen []string
	a.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		seen = append(seen, r.Header.Get("Authorization"))
		b, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(b), "function") || r.URL.Path != "/v1/responses" {
			t.Fatal(string(b))
		}
		return reply(200, `{"id":"r1","model":"private","output":[{"type":"function_call","name":"add"}]}`)
	})
	for _, body := range []string{
		`{"model":"Auto","input":"test","tools":[{"type":"function","name":"add"}]}`,
		`{"model":"Auto","previous_response_id":"r1","input":[{"type":"function_call_output","output":"3"}]}`,
	} {
		w := call(a.api(), "POST", responses, keys["bot"], body)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "function_call") {
			t.Fatal(w.Body)
		}
	}
	if len(seen) != 2 || seen[0] != seen[1] {
		t.Fatal("lost pin")
	}
	for _, body := range []string{
		`{"model":"Auto","input":"x","previous_response_id":"r1"}`,
		`{"model":"Auto","input":"x","tools":[{"type":"web_search"}]}`,
		`{"model":"Auto","input":"x","models":["paid"]}`,
		`{"model":"Auto","input":"x","plugins":[]}`,
		`{"model":"Auto","input":"x","n":2}`,
	} {
		if call(a.api(), "POST", responses, keys["dev"], body).Code != 400 {
			t.Fatal(body)
		}
	}
}
func TestInterruptedStreamAndReconciliation(t *testing.T) {
	a, keys, owner := setup(t)
	calls := 0
	a.client.Transport = transport(func(*http.Request) (*http.Response, error) {
		calls++
		return reply(200, "data: {\"model\":\"private\",\"choices\":[]}\n\ndata: {broken\n")
	})
	w := call(a.api(), "POST", chat, keys["dev"], `{"model":"Flash-OpenRouter:paid","stream":true,"messages":["x"]}`)
	if calls != 1 || !w.Flushed || strings.Contains(w.Body.String(), "private") || a.Logs[0].Status != "unresolved" {
		t.Fatal(w.Body, a.Logs)
	}
	if call(a.api(), "POST", chat, keys["dev"], req(paidID)).Code != 402 {
		t.Fatal("unresolved hold lost")
	}
	payload := encode(map[string]any{"ID": a.Logs[0].ID, "Cost": 0})
	if call(a.admin(), "POST", "/admin/resolve", owner, payload).Code != 200 || a.Logs[0].Cost != 0 {
		t.Fatal("reconciliation")
	}
}
func TestConcurrentBudget(t *testing.T) {
	a, keys, _ := setup(t)
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	a.client.Transport = transport(func(*http.Request) (*http.Response, error) {
		started <- struct{}{}
		select {
		case <-release:
		case <-time.After(2 * time.Second):
		}
		return reply(200, okBody)
	})
	done := make(chan int)
	go func() { done <- call(a.api(), "POST", chat, keys["dev"], req(paidID)).Code }()
	<-started
	second := call(a.api(), "POST", chat, keys["dev"], req(paidID))
	close(release)
	if <-done != 200 || second.Code != 402 {
		t.Fatal("budget race", second.Code)
	}
}
func TestEncryptedStateAndBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateway.state")
	master, owner := token(), token()
	a, err := openApp(path, master, owner)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := a.configure(fixtures())
	if err != nil {
		t.Fatal(err)
	}
	a.Health["key/a"] = Health{Until: 123456789}
	a.Logs = []Event{{Status: "pending", Cost: 1}}
	if err := a.save(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(raw), "secret-one") || strings.Contains(string(raw), keys["bot"]) {
		t.Fatal("credentials exposed")
	}
	if _, err := openApp(path, token(), owner); err == nil {
		t.Fatal("wrong key accepted")
	}
	if err := os.WriteFile(path+".backup", raw, 0600); err != nil {
		t.Fatal(err)
	}
	b, err := openApp(path+".backup", master, owner)
	if err != nil || b.Health["key/a"].Until != 123456789 || b.lookup(digest(keys["bot"])).ID != "bot" || b.Logs[0].Status != "unresolved" {
		t.Fatal("restore failed", err)
	}
}

func TestCatalogImportLimits(t *testing.T) {
	a, _, owner := setup(t)
	a.client.Transport = transport(func(*http.Request) (*http.Response, error) {
		return reply(200, `{"data":[
			{"id":"~recursive/flint-latest:free","context_length":262144,"top_provider":{"max_completion_tokens":235929},"supported_parameters":["tools"]},
			{"id":"small","context_length":4096,"top_provider":{"max_completion_tokens":null}},
			{"id":"large","context_length":65536},
			{"id":"capped","context_length":2048,"top_provider":{"max_completion_tokens":8192}},
			{"id":"unknown"}
		]}`)
	})
	w := call(a.admin(), "POST", "/admin/sync?key=a", owner, "")
	var rows []struct {
		ID              string
		Context, Output int
		Tools           bool
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &rows) != nil || len(rows) != 5 {
		t.Fatal(w.Code, w.Body)
	}
	for i, want := range []int{235929, 4096, 8192, 2048, 0} {
		if rows[i].Output != want {
			t.Errorf("%s output = %d, want %d", rows[i].ID, rows[i].Output, want)
		}
	}
	m := Model{ID: "flint-or:free", Provider: "OR", Upstream: rows[0].ID, Tier: "free",
		Context: rows[0].Context, Output: rows[0].Output, Chat: true, Stream: true, Tools: rows[0].Tools}
	c := fixtures()
	c.Models = append(c.Models, m)
	if _, err := a.configure(c); err != nil {
		t.Fatalf("cannot save imported Flint listing: %v", err)
	}
	a.Config.Models[2].Output = 8192
	if _, err := a.syncCatalog(context.Background(), "a", false); err != nil {
		t.Fatal(err)
	}
	if a.Config.model(m.ID).Output != 8192 {
		t.Fatal("sync changed the configured output limit")
	}
}

func TestModelValidationMessages(t *testing.T) {
	for _, tc := range []struct {
		change func(*Model)
		field  string
	}{
		{func(m *Model) { m.Context = 0 }, "context window"},
		{func(m *Model) { m.Output = 0 }, "output limit"},
		{func(m *Model) { m.Output = m.Context + 1 }, "output limit"},
		{func(m *Model) { m.Chat, m.Responses = false, false }, "Chat or Responses"},
	} {
		c := fixtures()
		tc.change(&c.Models[0])
		err := c.validate()
		if err == nil || !strings.Contains(err.Error(), tc.field) || !strings.Contains(err.Error(), freeID) {
			t.Errorf("wanted %s and model ID, got %v", tc.field, err)
		}
	}
}

func TestCatalogPricingAndExpiry(t *testing.T) {
	a, _, _ := setup(t)
	a.Config.Models[0].Manual = false
	body := `{"data":[{"id":"deepseek/flash:free","pricing":{"prompt":"0","completion":"0"}},{"id":"deepseek/flash","pricing":{"prompt":"0.000001","completion":"0.000002","input_cache_read":"0.0000001"}}]}`
	a.client.Transport = transport(func(*http.Request) (*http.Response, error) { return reply(200, body) })
	rows, err := a.syncCatalog(context.Background(), "a", false)
	if err != nil || rows[1].Rate.Input != 1 || a.Config.Models[1].Price.Source != "owner" {
		t.Fatal(err, rows)
	}
	now := a.now().Unix()
	m := a.Config.Models[0]
	if !m.available(now) || m.available(now+86401) {
		t.Fatal("rate freshness")
	}
	m.Until = now
	if m.available(now) {
		t.Fatal("expired allowance")
	}
	body = strings.Replace(body, `"prompt":"0"`, `"prompt":"0.000003"`, 1)
	if _, err = a.syncCatalog(context.Background(), "a", false); err != nil || a.Config.Models[0].Enabled {
		t.Fatal("price change not blocked")
	}
	for _, provider := range []string{"TokenHarbor", "DeepSeek", "Alibaba", "NVIDIA", "Custom"} {
		a.Config.Providers[0].Kind = provider
		rows, err = a.syncCatalog(context.Background(), "a", true)
		if err != nil || len(rows) != 2 || rows[0].Rate != nil {
			t.Fatal(provider, "unverified rate")
		}
	}
}

func TestBandsAndMonthlyBudget(t *testing.T) {
	a, keys, _ := setup(t)
	when := time.Date(2026, 12, 30, 22, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return when }
	m := &a.Config.Models[1]
	m.Bands = []Band{{StartUTC: 20, EndUTC: 4, MaxInput: 100, Input: 0.5, Cached: 0.05, Output: 1}}
	if err := a.Config.validate(); err != nil {
		t.Fatal(err)
	}
	a.client.Transport = transport(func(*http.Request) (*http.Response, error) {
		return reply(200, `{"usage":{"prompt_tokens":80,"completion_tokens":10,"prompt_tokens_details":{"cached_tokens":20}}}`)
	})
	a.Config.Agents[1].Monthly = 0.01202
	invoke := func() int { return call(a.api(), "POST", chat, keys["dev"], req(paidID)).Code }
	if invoke() != 200 || a.Logs[0].Status != "estimated" || a.Logs[0].Cost != 0.000041 {
		t.Fatal(a.Logs)
	}
	when = when.Add(24 * time.Hour)
	if invoke() != 402 {
		t.Fatal("monthly ceiling was reset too soon")
	}
	when = when.Add(30 * time.Hour)
	if invoke() != 200 || a.Logs[1].Rate.Input != 1 || a.Logs[0].Rate.Input != 0.5 {
		t.Fatal(a.Logs)
	}
	e := Event{At: when.Add(-6 * time.Hour).Unix(), Input: 101, Rate: m.Price}
	m.estimate(&e)
	if e.Rate.Input != 1 {
		t.Fatal("incorrect context band")
	}
}
func TestCancellationLimitsAndCooldown(t *testing.T) {
	a, keys, _ := setup(t)
	a.Config.Agents[0].Wait = 30
	a.Config.Agents[0].RPM = 1
	when := time.Now()
	a.now = func() time.Time { return when }
	a.Health["key/a"] = Health{Until: when.Unix() + 10}
	a.Health["key/b"] = Health{Until: when.Unix() + 10}
	r := httptest.NewRequest("POST", chat, strings.NewReader(req(freeID)))
	r.Header.Set("Authorization", "Bearer "+keys["bot"])
	ctx, cancel := context.WithCancel(r.Context())
	cancel()
	a.api().ServeHTTP(httptest.NewRecorder(), r.WithContext(ctx))
	when = when.Add(11 * time.Second)
	a.client.Transport = transport(func(*http.Request) (*http.Response, error) { return reply(200, `{"choices":[]}`) })
	if call(a.api(), "POST", chat, keys["bot"], req(freeID)).Code != 200 || call(a.api(), "POST", chat, keys["bot"], req(freeID)).Code != 429 {
		t.Fatal("recovery or RPM")
	}
	a.Config.Paused = true
	if call(a.api(), "POST", chat, keys["bot"], req(freeID)).Code != 503 {
		t.Fatal("pause bypassed")
	}
}
func TestResponseStreamAndCredentialRejection(t *testing.T) {
	a, keys, _ := setup(t)
	count := 0
	a.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		count++
		if count == 1 {
			return reply(401, "private upstream error")
		}
		return reply(200, "event: response.completed\ndata: "+`{"type":"response.completed","response":{"id":"r","model":"private","usage":{"input_tokens":10,"output_tokens":1}}}`+"\n\n")
	})
	w := call(a.api(), "POST", responses, keys["bot"], `{"model":"Auto","input":"hello","stream":true}`)
	if !w.Flushed || count != 2 || !a.Health["key/a"].Invalid || strings.Contains(w.Body.String(), "private") || !strings.Contains(w.Body.String(), "Auto") || a.Pins[pinID("bot", "r")].Key != "b" {
		t.Fatal(w.Body, a.Health, a.Pins)
	}
}
func TestEndToEndConfiguration(t *testing.T) {
	owner := token()
	a, err := openApp("", token(), owner)
	if err != nil {
		t.Fatal(err)
	}
	admin := a.admin()
	for _, asset := range []string{"/", "/app.js", "/style.css"} {
		w := call(admin, "GET", asset, "", "")
		if w.Code != 200 || w.Body.Len() < 100 || w.Header().Get("Content-Security-Policy") == "" {
			t.Fatal(asset)
		}
	}
	payload := encode(map[string]any{"Config": fixtures(), "Revision": 0})
	w := call(admin, "PUT", "/admin/config", owner, payload)
	var keys map[string]string
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &keys) != nil || !strings.HasPrefix(keys["bot"], "dr_sk_") {
		t.Fatal(w.Body)
	}
	if call(a.api(), "GET", "/v1/models", keys["bot"], "").Code != 200 {
		t.Fatal("issued key unusable")
	}
	if strings.Contains(call(admin, "GET", "/admin/state", owner, "").Body.String(), keys["bot"]) {
		t.Fatal("re-exposed agent credential")
	}
}
