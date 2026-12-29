package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type Provider struct {
	ID, Name, Kind, URL string
	Enabled             bool
}
type Key struct {
	ID, Provider, Name, Group string
	Priority                  int
	Enabled, Free, Paid       bool
	Models                    []string // optional upstream IDs
	Secret                    string   `json:",omitempty"`
}
type Price struct {
	Input, Cached, Output float64 // USD per million tokens
	Source                string
	At                    int64
}
type Model struct {
	Bands                                                   []Band
	ID, Provider, Upstream, Tier                            string
	Enabled, Chat, Responses, Tools, Vision, Stream, Manual bool
	Context, Output                                         int
	Until                                                   int64
	Price                                                   Price
	Blocked                                                 string
}
type Route struct {
	Smart  bool
	ID     string
	Models []string
}
type Agent struct {
	ID, Policy, Default                string
	Enabled                            bool
	Models, Providers                  []string
	Daily, Monthly                     float64
	RPM, TPM, Concurrent, Output, Wait int
}
type Config struct {
	Providers         []Provider
	Keys              []Key
	Models            []Model
	Routes            []Route
	Agents            []Agent
	Paused, AllowPaid bool
}
type Event struct {
	Provider, Outcome                     string
	Decision                              string
	ID, Agent, Model, Target, Key, Status string
	At, MS, Input, Cached, Output         int64
	Cost                                  float64
	Rate                                  Price
}
type Pin struct {
	Target, Key string
	At          int64
}
type Health struct {
	Invalid bool
	Until   int64
}
type State struct {
	Config   Config
	Revision int64
	Hashes   map[string]string
	Health   map[string]Health
	Pins     map[string]Pin
	Logs     []Event
	Spent    map[string]float64
}
type minute struct {
	Window        int64
	Calls, Tokens int
}
type App struct {
	catalogs map[string]catalogSnapshot
	discover chan struct{}
	mu       sync.Mutex
	State
	path   string
	seal   cipher.AEAD
	owner  string
	client *http.Client
	now    func() time.Time
	next   map[string]int
	active map[string]int
	rates  map[string]minute
	failed bool
}

func token() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}
func digest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

func newSeal(raw []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func openApp(path, master, owner string) (*App, error) {
	raw, err := base64.RawURLEncoding.DecodeString(master)
	if err != nil || len(raw) != 32 || len(owner) < 32 || master == owner {
		return nil, errors.New("use separate DROUTER_MASTER and DROUTER_ADMIN secrets from drouter init")
	}
	seal, err := newSeal(raw)
	if err != nil {
		return nil, err
	}
	a := &App{catalogs: map[string]catalogSnapshot{}, discover: make(chan struct{}, 1), path: path, seal: seal, owner: digest(owner), now: time.Now,
		next: map[string]int{}, active: map[string]int{}, rates: map[string]minute{},
		client: &http.Client{Timeout: 150 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		State: State{Config: Config{Providers: []Provider{}, Keys: []Key{}, Models: []Model{}, Agents: []Agent{}, Routes: []Route{}},
			Hashes: map[string]string{}, Health: map[string]Health{}, Pins: map[string]Pin{}, Spent: map[string]float64{}, Logs: []Event{}}}
	if path == "" {
		return a, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return a, a.save()
	}
	if err != nil {
		return nil, err
	}
	plain, err := seal.Open(nil, nil, b, nil)
	if err != nil {
		return nil, errors.New("cannot decrypt state file")
	}
	if err = json.Unmarshal(plain, &a.State); err != nil {
		return nil, err
	}
	for i, e := range a.Logs {
		if e.Status == "pending" {
			a.Logs[i].Status = "unresolved"
		}
	}
	return a, nil
}

// Called with the mutex held. Stop dispatch after a persistence error.
func (a *App) save() (err error) {
	if a.failed {
		return errors.New("storage unavailable")
	}
	if a.path == "" {
		return nil
	}
	defer func() {
		if err != nil {
			a.failed = true
		}
	}()
	b, err := json.Marshal(a.State)
	if err != nil {
		return err
	}
	dir := filepath.Dir(a.path)
	f, err := os.CreateTemp(dir, ".drouter-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(a.seal.Seal(nil, nil, b, nil))
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), a.path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
