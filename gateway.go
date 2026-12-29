package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

func send(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}
func problem(w http.ResponseWriter, status int, msg string) {
	send(w, status, map[string]any{"error": map[string]any{"message": msg, "type": "drouter_error", "code": status}})
}
func bearer(r *http.Request) string {
	v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return ""
	}
	return digest(v)
}
func (a *App) lookup(hash string) Agent {
	for id, h := range a.Hashes {
		if subtle.ConstantTimeCompare([]byte(hash), []byte(h)) == 1 {
			return a.Config.agent(id)
		}
	}
	return Agent{}
}
func (a *App) api() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.failed {
			problem(w, 503, "unavailable")
			return
		}
		send(w, 200, map[string]bool{"ready": true})
	})
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		defer a.mu.Unlock()
		u := a.lookup(bearer(r))
		if !u.Enabled {
			problem(w, 401, "invalid agent key")
			return
		}
		ids := []string{}
		for id := range a.catalog(u) {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		rows := []any{}
		for _, id := range ids {
			rows = append(rows, map[string]any{"id": id, "object": "model", "created": 0, "owned_by": "drouter"})
		}
		send(w, 200, map[string]any{"object": "list", "data": rows})
	})
	mux.HandleFunc("POST /v1/chat/completions", a.infer)
	mux.HandleFunc("POST /v1/responses", a.infer)
	return mux
}

type request struct {
	body                             map[string]any
	name, previous                   string
	stream, tools, vision, responses bool
	output, input                    int
}

func parseRequest(r *http.Request) (request, error) {
	q := request{responses: r.URL.Path == "/v1/responses"}
	bad := errors.New("unsupported request field, tool or input")
	raw, err := io.ReadAll(io.LimitReader(r.Body, 8<<20+1))
	if err != nil || len(raw) > 8<<20 {
		return q, bad
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if d.Decode(&q.body) != nil || d.Decode(new(any)) != io.EOF {
		return q, bad
	}
	// Build a new request from known fields. Never accept provider routing,
	// fallback lists, billable plugins, hosted tools or service tier changes.
	for k, v := range q.body {
		switch k {
		case "model":
			s, ok := v.(string)
			if !ok {
				return q, bad
			}
			q.name = s
		case "stream":
			s, ok := v.(bool)
			if !ok {
				return q, bad
			}
			q.stream = s
		case "previous_response_id":
			s, ok := v.(string)
			if !ok || !q.responses {
				return q, bad
			}
			q.previous = s
		case "tools":
			list, ok := v.([]any)
			if !ok {
				return q, bad
			}
			for _, x := range list {
				t, ok := x.(map[string]any)
				if !ok || t["type"] != "function" {
					return q, bad
				}
			}
			q.tools = len(list) > 0
		case "max_tokens", "max_completion_tokens", "max_output_tokens":
			n, ok := v.(json.Number)
			i, e := strconv.Atoi(string(n))
			if !ok || e != nil || i <= 0 || q.output != 0 || (k == "max_output_tokens") != q.responses {
				return q, bad
			}
			q.output = i
		case "n":
			if v != json.Number("1") {
				return q, bad
			}
		case "input", "messages", "instructions", "temperature", "top_p", "stop", "seed", "frequency_penalty", "presence_penalty", "logit_bias", "logprobs", "top_logprobs", "user", "stream_options", "tool_choice", "parallel_tool_calls", "response_format", "text", "reasoning", "reasoning_effort", "include", "store", "metadata", "truncation", "prompt_cache_key", "safety_identifier":
		default:
			return q, bad
		}
	}
	content := q.body["messages"]
	if q.responses {
		content = q.body["input"]
	}
	if content == nil {
		return q, bad
	}
	var inspect func(any) bool
	inspect = func(value any) bool {
		switch v := value.(type) {
		case []any:
			for _, x := range v {
				if !inspect(x) {
					return false
				}
			}
		case map[string]any:
			if typ, ok := v["type"].(string); ok {
				switch typ {
				case "image_url", "input_image":
					q.vision = true
				case "function_call", "function_call_output", "function":
					q.tools = true
				case "message", "text", "input_text", "output_text", "reasoning", "summary_text", "refusal", "item_reference":
				default:
					return false
				}
			}
			if v["tool_calls"] != nil || v["role"] == "tool" {
				q.tools = true
			}
			for _, x := range v {
				if !inspect(x) {
					return false
				}
			}
		}
		return true
	}
	if !inspect(content) || q.responses && q.body["messages"] != nil || !q.responses && q.body["input"] != nil {
		return q, bad
	}
	q.input = len(raw) // conservative byte allowance for text and tool schemas
	return q, nil
}

// Use request metadata already available to the gateway. No classification calls.
func (q request) complexity() string {
	effort, _ := q.body["reasoning_effort"].(string)
	if r, ok := q.body["reasoning"].(map[string]any); ok {
		if e, ok := r["effort"].(string); ok {
			effort = e
		}
	}
	switch {
	case q.vision:
		return "vision"
	case effort == "high" || effort == "xhigh":
		return "reasoning"
	case q.input >= 8192:
		return "large request"
	case q.output >= 2048:
		return "long output"
	}
	return ""
}

func (q request) compatible(m Model) bool {
	return (q.responses && m.Responses || !q.responses && m.Chat) && (!q.stream || m.Stream) && (!q.tools || m.Tools) && (!q.vision || m.Vision) && q.output <= m.Output && q.input+q.output <= m.Context
}
func pinID(agent, previous string) string { return digest(agent + " " + previous) }
func (a *App) pick(q request, u Agent, tried map[string]bool) (choice, int64, int) {
	list := a.catalogFor(u, q)[q.name]
	if len(list) == 0 {
		return choice{}, 0, 403
	}
	var eligible []choice
	priority := 0
	var reset int64
	compatible := false
	pin := a.Pins[pinID(u.ID, q.previous)]
	for _, v := range list {
		if !q.compatible(v.M) || q.previous != "" && (pin.Target != v.M.ID || pin.Key != v.K.ID) {
			continue
		}
		compatible = true
		until := a.Health[group(v.K)].Until
		if until > a.now().Unix() {
			if reset == 0 || until < reset {
				reset = until
			}
			continue
		}
		if tried[v.K.ID+" "+v.M.ID] {
			continue
		}
		if len(eligible) > 0 && v.M.ID != eligible[0].M.ID {
			break
		}
		if len(eligible) == 0 || v.K.Priority < priority {
			eligible = nil
			priority = v.K.Priority
		}
		if v.K.Priority == priority {
			eligible = append(eligible, v)
		}
	}
	if !compatible {
		return choice{}, 0, 400
	}
	if len(eligible) == 0 {
		return choice{}, reset, 429
	}
	id := eligible[0].M.ID
	i := a.next[id] % len(eligible)
	a.next[id]++
	return eligible[i], 0, 0
}

func (a *App) reserve(u Agent, v choice, q request) (Event, int) {
	m := v.M
	now := a.now().Unix()
	e := Event{Provider: v.P.ID, Decision: v.Decision, ID: token(), Agent: u.ID, Model: q.name, Target: m.ID, Key: v.K.ID, At: now, Status: "pending", Rate: m.Price}
	if m.Tier == "paid" {
		// Use the published maximum context for both input and output as
		// appropriate. Account for cached rates that exceed normal input.
		e.Cost = math.Ceil(float64(m.Context)*max(m.Price.Input, m.Price.Cached)+float64(m.Output)*m.Price.Output) / 1e6
		day, month := periods(u.ID, now)
		if a.Spent[day]+e.Cost > u.Daily || a.Spent[month]+e.Cost > u.Monthly {
			return Event{}, 402
		}
		a.Spent[day] += e.Cost
		a.Spent[month] += e.Cost
	}
	a.Logs = append(a.Logs, e)
	if len(a.Logs) > 500 {
		for i, l := range a.Logs {
			if l.Status != "pending" && l.Status != "unresolved" {
				a.Logs = slices.Delete(a.Logs, i, i+1)
				break
			}
		}
	}
	if a.save() != nil {
		return Event{}, 503
	}
	return e, 0
}

type usage struct {
	Prompt        int64    `json:"prompt_tokens"`
	Completion    int64    `json:"completion_tokens"`
	Input         int64    `json:"input_tokens"`
	Output        int64    `json:"output_tokens"`
	Cost          *float64 `json:"cost"`
	PromptDetails struct {
		Cached int64 `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	InputDetails struct {
		Cached int64 `json:"cached_tokens"`
	} `json:"input_tokens_details"`
}
type result struct {
	usage      *usage
	responseID string
	status     int
	done       bool
	retry      int64
}

func (a *App) settle(e *Event, cost float64, status string) {
	day, month := periods(e.Agent, e.At)
	a.Spent[day] += cost - e.Cost
	a.Spent[month] += cost - e.Cost
	e.Cost = cost
	e.Status = status
}
func (a *App) finish(e Event, v choice, res result, start time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	e.MS = time.Since(start).Milliseconds()
	e.Status = "unresolved"
	e.Outcome = "failed"
	if res.status == 200 && res.done {
		e.Outcome = "completed"
	}
	h := "key/" + v.K.ID
	if res.status == 401 && a.Config.key(v.K.ID).Secret == v.K.Secret {
		a.Health[h] = Health{Invalid: true}
	}
	if res.status == 429 {
		k := group(v.K)
		health := a.Health[k]
		health.Until = max(health.Until, res.retry)
		a.Health[k] = health
	}
	if res.status >= 400 && res.status < 500 {
		a.settle(&e, 0, "HTTP "+strconv.Itoa(res.status))
	} else if res.done {
		if res.responseID != "" && a.Config.key(v.K.ID).Secret == v.K.Secret && a.Config.model(v.M.ID).Upstream == v.M.Upstream {
			a.Pins[pinID(e.Agent, res.responseID)] = Pin{v.M.ID, v.K.ID, e.At}
			for id, p := range a.Pins {
				if p.At < e.At-30*86400 {
					delete(a.Pins, id)
				}
			}
		}
		if v.M.Tier == "free" {
			e.Status = "free"
		}
		if s := res.usage; s != nil {
			e.Input = max(s.Prompt, s.Input)
			e.Output = max(s.Completion, s.Output)
			e.Cached = max(s.PromptDetails.Cached, s.InputDetails.Cached)
			if s.Cost != nil && *s.Cost >= 0 && (v.P.Kind == "OpenRouter" || v.M.Tier == "free" && *s.Cost > 0) {
				a.settle(&e, *s.Cost, "confirmed")
				if v.M.Tier == "free" && *s.Cost > 0 {
					a.Config.Paused = true
					a.Revision++
				}
			} else if v.M.Tier == "paid" && e.Input > 0 && e.Output > 0 && e.Cached >= 0 && e.Cached <= e.Input {
				cost := v.M.estimate(&e)
				a.settle(&e, cost, "estimated")
			}
		}
	} else if e.Cost == 0 {
		e.Status = "interrupted"
	}
	if res.status >= 500 {
		e.Status = "HTTP " + strconv.Itoa(res.status)
		if e.Cost > 0 {
			e.Status = "unresolved"
		}
	}
	for i := range a.Logs {
		if a.Logs[i].ID == e.ID {
			a.Logs[i] = e
			break
		}
	}
	a.save()
}

func (a *App) infer(w http.ResponseWriter, r *http.Request) {
	hash := bearer(r)
	a.mu.Lock()
	agent := a.lookup(hash)
	a.mu.Unlock()
	if !agent.Enabled {
		problem(w, 401, "invalid agent key")
		return
	}
	q, err := parseRequest(r)
	if err != nil {
		problem(w, 400, err.Error())
		return
	}
	if q.name == "" {
		q.name = agent.Default
	}
	deadline := time.Now().Add(time.Duration(agent.Wait) * time.Second)
	tried := map[string]bool{}
	counted := false
	defer func() {
		if counted {
			a.mu.Lock()
			a.active[agent.ID]--
			a.mu.Unlock()
		}
	}()
	attempts := 0
	for attempts < 3 {
		a.mu.Lock()
		u := a.lookup(hash)
		if !u.Enabled {
			a.mu.Unlock()
			problem(w, 401, "revoked")
			return
		}
		if a.failed || a.Config.Paused {
			a.mu.Unlock()
			problem(w, 503, "gateway paused")
			return
		}
		v, at, code := a.pick(q, u, tried)
		if code != 0 {
			wait := at - a.now().Unix()
			a.mu.Unlock()
			if wait > 0 && wait <= 60 && time.Duration(wait)*time.Second <= time.Until(deadline)+10*time.Millisecond {
				select {
				case <-r.Context().Done():
					return
				case <-time.After(time.Duration(wait) * time.Second):
					clear(tried)
					continue
				}
			}
			if wait > 0 {
				w.Header().Set("Retry-After", strconv.FormatInt(wait, 10))
			}
			problem(w, code, map[int]string{429: "no capacity available", 403: "model unavailable", 400: "incompatible request or unknown continuation"}[code])
			return
		}
		out := q.output
		if out == 0 {
			out = min(v.M.Output, v.M.Context-q.input)
			if u.Output > 0 {
				out = min(out, u.Output)
			}
		}
		if out <= 0 || u.Output > 0 && out > u.Output {
			a.mu.Unlock()
			problem(w, 400, "output limit exceeded")
			return
		}
		if !counted || u.TPM > 0 {
			win := a.now().Unix() / 60
			rate := a.rates[u.ID]
			if rate.Window != win {
				rate = minute{Window: win}
			}
			allowance := q.input + out
			if q.vision || q.previous != "" {
				allowance = v.M.Context + out
			}
			if !counted && (u.Concurrent > 0 && a.active[u.ID] >= u.Concurrent || u.RPM > 0 && rate.Calls >= u.RPM) || u.TPM > 0 && rate.Tokens+allowance > u.TPM {
				a.mu.Unlock()
				problem(w, 429, "agent limit reached")
				return
			}
			if !counted {
				rate.Calls++
			}
			rate.Tokens += allowance
			a.rates[u.ID] = rate
			if !counted {
				a.active[u.ID]++
			}
			counted = true
		}
		e, code := a.reserve(u, v, q)
		a.mu.Unlock()
		if code != 0 {
			problem(w, code, "budget or storage unavailable")
			return
		}
		attempts++
		tried[v.K.ID+" "+v.M.ID] = true
		start := time.Now()
		res := a.forward(w, r.Context(), q, v, out)
		a.finish(e, v, res, start)
		if res.status == 0 {
			problem(w, 502, "upstream interrupted")
			return
		}
		if res.status == 200 {
			return
		}
		if res.status == 401 || res.status == 429 || (res.status == 502 || res.status == 503) && v.M.Tier == "free" {
			if r.Context().Err() != nil {
				return
			}
			continue
		}
		if res.status >= 400 && res.status < 500 {
			problem(w, res.status, "upstream rejected the request")
			return
		}
		problem(w, 502, "upstream unavailable")
		return
	}
	problem(w, 503, "attempt limit reached")
}

func (a *App) forward(w http.ResponseWriter, ctx context.Context, q request, v choice, out int) result {
	endpoint := "/chat/completions"
	field := "max_tokens"
	if q.responses {
		endpoint = "/responses"
		field = "max_output_tokens"
	}
	q.body["model"] = v.M.Upstream
	if q.stream && !q.responses {
		q.body["stream_options"] = map[string]bool{"include_usage": true}
	}
	if q.output == 0 {
		q.body[field] = out
	}
	b, _ := json.Marshal(q.body)
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(v.P.URL, "/")+endpoint, bytes.NewReader(b))
	if err != nil {
		return result{}
	}
	req.Header.Set("Authorization", "Bearer "+v.K.Secret)
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		return result{}
	}
	defer resp.Body.Close()
	res := result{status: resp.StatusCode}
	if res.status != 200 {
		if res.status == 429 {
			s := resp.Header.Get("Retry-After")
			sec, err := strconv.Atoi(s)
			if err != nil || sec <= 0 {
				sec = 60
			}
			res.retry = a.now().Unix() + int64(sec)
			if t, err := http.ParseTime(s); err == nil && t.After(a.now()) {
				res.retry = t.Unix()
			}
			if n, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
				if n > 1e12 {
					n /= 1000
				}
				res.retry = max(res.retry, n)
			}
		}
		return res
	}
	if !q.stream {
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		if err != nil {
			return result{}
		}
		payload, ok := res.rewrite(raw, q)
		if !ok {
			return result{}
		}
		w.Header().Set("Content-Type", "application/json")
		_, err = w.Write(payload)
		res.done = err == nil
		return res
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(nil, 8<<20)
	for scanner.Scan() {
		line := scanner.Text()
		if data, ok := strings.CutPrefix(line, "data:"); ok {
			if strings.TrimSpace(data) == "[DONE]" {
				res.done = true
			} else {
				payload, valid := res.rewrite([]byte(data), q)
				if !valid {
					return res
				}
				line = "data: " + string(payload)
			}
		}
		if _, err := io.WriteString(w, line+"\n"); err != nil {
			return res
		}
		if line == "" {
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
	}
	return res
}

func (res *result) rewrite(raw []byte, q request) ([]byte, bool) {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || obj == nil || obj["error"] != nil && string(obj["error"]) != "null" {
		return nil, false
	}
	target := obj
	if q.responses && q.stream && obj["response"] != nil {
		target = nil
		if json.Unmarshal(obj["response"], &target) != nil || target == nil {
			return nil, false
		}
		if string(obj["type"]) == `"response.completed"` {
			res.done = true
		}
	}
	if target["model"] != nil {
		target["model"], _ = json.Marshal(q.name)
	}
	if q.responses && target["id"] != nil {
		json.Unmarshal(target["id"], &res.responseID)
	}
	if data := target["usage"]; data != nil && string(data) != "null" {
		var u usage
		if json.Unmarshal(data, &u) == nil {
			res.usage = &u
		}
	}
	if q.responses && q.stream && obj["response"] != nil {
		obj["response"], _ = json.Marshal(target)
	}
	payload, err := json.Marshal(obj)
	return payload, err == nil
}
