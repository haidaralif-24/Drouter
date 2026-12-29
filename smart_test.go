package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestSmartRoute(t *testing.T) {
	a, keys, _ := setup(t)
	c := fixtures()
	large := c.Models[0]
	large.ID = "Large:free"
	large.Upstream = "large:free"
	c.Models = append(c.Models, large)
	c.Routes[0].Models = append(c.Routes[0].Models, large.ID)
	c.Routes[0].Smart = true
	if _, err := a.configure(c); err != nil {
		t.Fatal(err)
	}
	q := request{name: "Auto", input: 40}
	check := func(want string) {
		t.Helper()
		v, _, code := a.pick(q, c.Agents[1], nil)
		if code != 0 || v.M.ID != want {
			t.Fatalf("got %q (%d), want %q", v.M.ID, code, want)
		}
	}
	check(freeID)
	q.input = 8192
	check(large.ID)
	q.input = 20
	q.body = map[string]any{"reasoning": map[string]any{"effort": "high"}}
	check(large.ID)
	q.responses = true
	q.previous = "continue"
	a.Pins[pinID("dev", "continue")] = Pin{Target: freeID, Key: "a"}
	check(freeID)
	q.previous = ""
	q.name = freeID
	check(freeID)
	q.name = "Auto"
	a.Config.Routes[0].Smart = false
	check(freeID)
	a.Config.Routes[0].Smart = true
	a.Config.Models[2].Tools = false
	q.tools = true
	check(freeID)
	a.Config.Models[2].Tools = true
	a.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(raw), large.Upstream) {
			t.Fatal("wrong target")
		}
		return reply(200, `{"usage":{"cost":0}}`)
	})
	w := call(a.api(), "POST", chat, keys["bot"], `{"model":"Auto","messages":["hello"],"reasoning_effort":"high"}`)
	if w.Code != 200 || a.Logs[0].Decision != "Smart · reasoning" {
		t.Fatal("missing decision", w.Code)
	}
	a.Config.Keys[0].Enabled = false
	a.Config.Keys[1].Enabled = false
	if w := call(a.api(), "POST", chat, keys["bot"], req("Auto")); w.Code != 403 {
		t.Fatal("free-only policy bypassed")
	}
	a.Config.AllowPaid = false
	if w := call(a.api(), "POST", chat, keys["dev"], req("Auto")); w.Code != 403 {
		t.Fatal("global switch bypassed")
	}
}
