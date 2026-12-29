package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type balanceLine struct {
	Label string
	Value float64
	Unit  string
}

// Only use documented endpoints on the key's configured provider. Never
// redirect a key from a custom URL to a preset's billing endpoint.
func (a *App) balance(ctx context.Context, id string) ([]balanceLine, error) {
	a.mu.Lock()
	k := a.Config.key(id)
	p := a.Config.provider(k.Provider)
	a.mu.Unlock()
	if !p.Enabled || !k.Enabled {
		return nil, errors.New("enable the provider and key first")
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	base := strings.TrimRight(p.URL, "/")
	get := func(url string, data any) bool {
		req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
		if err != nil {
			return false
		}
		req.Header.Set("Authorization", "Bearer "+k.Secret)
		res, err := a.client.Do(req)
		if err != nil {
			return false
		}
		defer res.Body.Close()
		d := json.NewDecoder(io.LimitReader(res.Body, 64<<10))
		return res.StatusCode == 200 && d.Decode(data) == nil && d.Decode(new(any)) == io.EOF
	}
	var lines []balanceLine
	switch {
	case p.Kind == "OpenRouter" && base == "https://openrouter.ai/api/v1":
		var account struct {
			Data struct {
				Total *float64 `json:"total_credits"`
				Used  *float64 `json:"total_usage"`
			}
		}
		if get(base+"/credits", &account) && account.Data.Total != nil && account.Data.Used != nil {
			left := *account.Data.Total - *account.Data.Used
			if !math.IsInf(left, 0) {
				lines = append(lines, balanceLine{"Account balance", left, "USD"})
			}
		}
		var key struct {
			Data struct {
				Remaining *float64                 `json:"limit_remaining"`
				Free      struct{ Remaining *int } `json:"free_model_daily_requests"`
			}
		}
		if get(base+"/key", &key) {
			if v := key.Data.Remaining; v != nil {
				lines = append(lines, balanceLine{"Key limit remaining", *v, "USD"})
			}
			if v := key.Data.Free.Remaining; v != nil {
				lines = append(lines, balanceLine{"Free requests left today", float64(*v), "requests"})
			}
		}
	case p.Kind == "DeepSeek" && (base == "https://api.deepseek.com" || base == "https://api.deepseek.com/v1"):
		var data struct {
			Balances []struct {
				Currency string
				Total    string `json:"total_balance"`
			} `json:"balance_infos"`
		}
		if get(strings.TrimSuffix(base, "/v1")+"/user/balance", &data) {
			for _, b := range data.Balances {
				n, err := strconv.ParseFloat(b.Total, 64)
				if err == nil && !math.IsNaN(n) && !math.IsInf(n, 0) && (b.Currency == "CNY" || b.Currency == "USD") {
					lines = append(lines, balanceLine{"Account balance", n, b.Currency})
				}
			}
		}
	case p.Kind == "TokenHarbor" && base == "https://tokenharbor.ai/v1":
		var data struct {
			Used     *int `json:"used_pct"`
			Plan     bool `json:"on_plan"`
			PlanUsed *int `json:"plan_used_pct"`
		}
		if get(strings.TrimSuffix(base, "/v1")+"/api/cli/free-tier", &data) {
			if n := data.Used; n != nil && *n >= 0 && *n <= 100 {
				lines = append(lines, balanceLine{"Free allowance left", float64(100 - *n), "%"})
			}
			if n := data.PlanUsed; data.Plan && n != nil && *n >= 0 && *n <= 100 {
				lines = append(lines, balanceLine{"Pass allowance left", float64(100 - *n), "%"})
			}
		}
	default:
		return nil, errors.New("balance lookup unavailable for this endpoint")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	current := a.Config.key(id)
	if !current.Enabled || current.Secret != k.Secret || current.Provider != p.ID || p != a.Config.provider(p.ID) {
		return nil, errors.New("provider or key changed, refresh and retry")
	}
	if len(lines) == 0 {
		return nil, errors.New("no balance or allowance available with this key")
	}
	return lines, nil
}
