package main

import (
	"net/http"
	"strings"
	"testing"
)

func TestBalanceMonitor(t *testing.T) {
	a, keys, owner := setup(t)
	path := "/admin/balance?key=a"
	if call(a.admin(), "POST", path, keys["dev"], "").Code != 401 {
		t.Fatal("agent read balance")
	}
	for _, tc := range []struct{ kind, url, endpoint, body, want string }{
		{"OpenRouter", "https://openrouter.ai/api/v1", "/api/v1/credits", `{"data":{"total_credits":12.5,"total_usage":2.25}}`, "10.25"},
		{"OpenRouter", "https://openrouter.ai/api/v1", "/api/v1/key", `{"data":{"limit_remaining":0,"free_model_daily_requests":{"remaining":23}}}`, "23"},
		{"DeepSeek", "https://api.deepseek.com/v1", "/user/balance", `{"balance_infos":[{"currency":"CNY","total_balance":"3.14"},{"currency":"USD","total_balance":"1"}]}`, "CNY"},
		{"TokenHarbor", "https://tokenharbor.ai/v1", "/api/cli/free-tier", `{"used_pct":25,"on_plan":true,"plan_used_pct":60}`, "75"},
	} {
		a.Config.Providers[0].Kind = tc.kind
		a.Config.Providers[0].URL = tc.url
		a.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer secret-one" {
				t.Fatal("bad balance request")
			}
			if r.URL.Path == tc.endpoint {
				return reply(200, tc.body)
			}
			return reply(403, "secret-one")
		})
		w := call(a.admin(), "POST", path, owner, "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), tc.want) || strings.Contains(w.Body.String(), "secret-one") {
			t.Fatalf("%s: %d %s", tc.kind, w.Code, w.Body)
		}
	}
	a.Config.Providers[0].Kind = "NVIDIA"
	a.client.Transport = transport(func(*http.Request) (*http.Response, error) {
		t.Fatal("unexpected unsupported provider call")
		return nil, nil
	})
	if call(a.admin(), "POST", path, owner, "").Code == 200 {
		t.Fatal("unsupported provider")
	}
	a.Config.Providers[0].Kind = "DeepSeek"
	a.Config.Providers[0].URL = "https://api.deepseek.com"
	a.client.Transport = transport(func(*http.Request) (*http.Response, error) {
		return reply(200, `{"balance_infos":[{"currency":"USD","total_balance":"NaN"}]}`)
	})
	if call(a.admin(), "POST", path, owner, "").Code == 200 {
		t.Fatal("invalid response")
	}
	if len(a.Spent) != 0 || len(a.Health) != 0 || len(a.Logs) != 0 {
		t.Fatal("balance checks must be informational")
	}
}
