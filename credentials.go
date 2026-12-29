package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
)

const credentialHeader = "drouter-credentials-v1."

// Only provider settings and their credentials travel between installations.
type credentials struct {
	Providers []Provider
	Keys      []Key
}

func (a *App) exportCredentials(w http.ResponseWriter, provider string) {
	var data credentials
	for _, p := range a.Config.Providers {
		if provider == "" || provider == p.ID {
			data.Providers = append(data.Providers, p)
		}
	}
	for _, k := range a.Config.Keys {
		if provider == "" || provider == k.Provider {
			data.Keys = append(data.Keys, k)
		}
	}
	if len(data.Providers) == 0 {
		problem(w, 400, "select a configured provider")
		return
	}
	plain, err := json.Marshal(data)
	if err != nil || len(plain) > 4<<20 {
		problem(w, 400, "export fewer providers at a time")
		return
	}
	var key [32]byte
	rand.Read(key[:])
	seal, err := newSeal(key[:])
	if err != nil {
		problem(w, 500, "cannot encrypt export")
		return
	}
	ciphertext := seal.Seal(nil, nil, plain, []byte(credentialHeader))
	send(w, 200, map[string]string{
		"Code": base64.RawURLEncoding.EncodeToString(key[:]),
		"File": credentialHeader + base64.RawURLEncoding.EncodeToString(ciphertext),
	})
}

func openCredentials(file, code string) (credentials, error) {
	var data credentials
	invalid := errors.New("check the credentials file and transfer code")
	body, ok := strings.CutPrefix(file, credentialHeader)
	key, err := base64.RawURLEncoding.Strict().DecodeString(code)
	if !ok || err != nil || len(key) != 32 {
		return data, invalid
	}
	seal, err := newSeal(key)
	if err != nil {
		return data, invalid
	}
	ciphertext, err := base64.RawURLEncoding.Strict().DecodeString(body)
	if err != nil {
		return data, invalid
	}
	plain, err := seal.Open(nil, nil, ciphertext, []byte(credentialHeader))
	if err != nil || json.Unmarshal(plain, &data) != nil || len(data.Providers) == 0 {
		return data, invalid
	}
	// Every key must belong to an endpoint in this file, even for a merge.
	if (Config{Providers: data.Providers, Keys: data.Keys}).validate() != nil {
		return data, invalid
	}
	return data, nil
}

type credentialPreview struct {
	Providers []Provider
	Keys      []keyPreview
	Changed   bool
}
type keyPreview struct {
	ID, Provider, Action string
	Free, Paid, Enabled  bool
}

func (a *App) importCredentials(w http.ResponseWriter, r *http.Request) {
	var in struct {
		File, Code     string
		Revision       *int64
		Replace, Apply bool
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 6<<20))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || in.Revision == nil || d.Decode(new(any)) != io.EOF {
		problem(w, 400, "invalid credentials request")
		return
	}
	data, err := openCredentials(in.File, in.Code)
	if err != nil {
		problem(w, 400, err.Error())
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if *in.Revision != a.Revision {
		problem(w, 409, "configuration changed, refresh and preview again")
		return
	}
	c, preview, err := a.Config.mergeCredentials(data, in.Replace)
	if err != nil {
		problem(w, 400, err.Error())
		return
	}
	if in.Apply && preview.Changed {
		if _, err := a.configure(c); err != nil {
			problem(w, 400, err.Error())
			return
		}
	}
	send(w, 200, preview)
}

func (c Config) mergeCredentials(data credentials, replace bool) (Config, credentialPreview, error) {
	preview := credentialPreview{Providers: data.Providers, Keys: []keyPreview{}}
	// Work on copies. configure fills blank secrets and updates model pricing in place.
	localKeys := c.Keys
	c.Providers = slices.Clone(c.Providers)
	c.Keys = slices.Clone(c.Keys)
	c.Models = slices.Clone(c.Models)
	for _, p := range data.Providers {
		local := c.provider(p.ID)
		if local.ID == "" {
			c.Providers = append(c.Providers, p)
			preview.Changed = true
		} else if local.URL != p.URL || local.Kind != p.Kind {
			return c, preview, fmt.Errorf("provider %q has a different endpoint or preset on this device", p.ID)
		}
	}
	for _, k := range data.Keys {
		i := slices.IndexFunc(c.Keys, func(v Key) bool { return v.ID == k.ID })
		action := "Add"
		switch {
		case i < 0:
			c.Keys = append(c.Keys, k)
			preview.Changed = true
		case c.Keys[i].Provider != k.Provider:
			return c, preview, fmt.Errorf("key %q belongs to a different provider on this device", k.ID)
		case reflect.DeepEqual(c.Keys[i], k):
			action = "Unchanged"
		case !replace:
			action = "Keep local"
		default:
			action = "Replace"
			c.Keys[i] = k
			preview.Changed = true
		}
		preview.Keys = append(preview.Keys, keyPreview{k.ID, k.Provider, action, k.Free, k.Paid, k.Enabled})
	}
	// Match the dashboard's save convention. Only a changed secret clears
	// credential errors and invalidates response continuations.
	for i, old := range localKeys {
		if old.Secret == c.Keys[i].Secret {
			c.Keys[i].Secret = ""
		}
	}
	if b, err := json.Marshal(c); err != nil || len(b) > (4<<20)-128 {
		return c, preview, errors.New("merged configuration exceeds the dashboard size limit")
	}
	return c, preview, nil
}
