package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const exportPath = "/admin/credentials/export"
const importPath = "/admin/credentials/import"

func downloadCredentials(t *testing.T, app *App, owner, provider string) map[string]any {
	t.Helper()
	w := call(app.admin(), "POST", exportPath+provider, owner, "")
	var data map[string]any
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &data) != nil {
		t.Fatalf("export failed: %d", w.Code)
	}
	code, file := data["Code"].(string), data["File"].(string)
	for _, private := range []string{code, owner, "secret-one", "OpenRouter", "example.invalid"} {
		if strings.Contains(file, private) {
			t.Fatal("private data in exported file")
		}
	}
	return data
}

func TestCredentialTransfer(t *testing.T) {
	src, agents, owner := setup(t)
	src.Config.Keys[0].Group = "account"
	src.Config.Keys[0].Models = []string{"deepseek/flash:free"}
	src.Config.Keys[1].Enabled = false
	src.Config.Keys[2].Free = true
	for _, path := range []string{exportPath, importPath} {
		if call(src.admin(), "POST", path, agents["dev"], "").Code != 401 || call(src.api(), "POST", path, owner, "").Code == 200 {
			t.Fatal("transfer available outside owner dashboard")
		}
	}
	in := downloadCredentials(t, src, owner, "")
	if downloadCredentials(t, src, owner, "")["Code"] == in["Code"] {
		t.Fatal("reused transfer code")
	}
	path := filepath.Join(t.TempDir(), "device.state")
	master, admin := token(), token()
	dst, err := openApp(path, master, admin)
	if err != nil {
		t.Fatal(err)
	}
	in["Revision"] = dst.Revision
	preview := call(dst.admin(), "POST", importPath, admin, encode(in))
	if preview.Code != 200 || strings.Contains(preview.Body.String(), "secret-") || !strings.Contains(preview.Body.String(), "OpenRouter") || len(dst.Config.Keys) != 0 || dst.Revision != 0 {
		t.Fatal("expected a redacted, read-only preview")
	}
	in["Apply"] = true
	if w := call(dst.admin(), "POST", importPath, admin, encode(in)); w.Code != 200 || strings.Contains(w.Body.String(), "secret-") {
		t.Fatal("failed to import privately")
	}
	dst, err = openApp(path, master, admin)
	if err != nil {
		t.Fatal(err)
	}
	c := dst.Config
	if !reflect.DeepEqual(c.Providers, src.Config.Providers) || !reflect.DeepEqual(c.Keys, src.Config.Keys) || c.AllowPaid || len(c.Agents)+len(c.Models)+len(c.Routes)+len(dst.Hashes) != 0 {
		t.Fatal("unexpected data after restart")
	}
	if call(dst.admin(), "POST", importPath, admin, encode(in)).Code != 409 {
		t.Fatal("accepted a stale preview")
	}
	in["Revision"] = dst.Revision
	if call(dst.admin(), "POST", importPath, admin, encode(in)).Code != 200 || dst.Revision != 1 || len(dst.Config.Keys) != 3 {
		t.Fatal("repeat import must be a no-op")
	}
}

func TestCredentialImportMerge(t *testing.T) {
	src, _, owner := setup(t)
	dst, agents, admin := setup(t)
	src.Config.Providers = append(src.Config.Providers, Provider{ID: "skip", URL: "https://skip.invalid"})
	src.Config.Keys = append(src.Config.Keys, Key{ID: "skip-key", Provider: "skip", Free: true, Secret: "skip-secret"})
	src.Config.Keys[0].Secret = "rotated"
	src.Config.Keys[0].Paid = true
	src.Config.Keys[1].Priority = 10
	src.Config.Keys = append(src.Config.Keys, Key{ID: "extra", Provider: "OR", Free: true, Secret: "extra-secret"})
	dst.Health["key/a"] = Health{Invalid: true}
	dst.Health["key/b"] = Health{Invalid: true}
	dst.Pins["pin"] = Pin{Target: freeID, Key: "a"}
	dst.Spent["dev"] = 1
	originalModels := encode(dst.Config.Models)
	in := downloadCredentials(t, src, owner, "?provider=OR")
	in["Apply"] = true
	post := func() int {
		in["Revision"] = dst.Revision
		return call(dst.admin(), http.MethodPost, importPath, admin, encode(in)).Code
	}
	if post() != 200 || len(dst.Config.Providers) != 1 || len(dst.Config.Keys) != 4 || dst.Config.key("a").Paid || dst.Config.key("a").Secret != "secret-one" || !dst.Health["key/a"].Invalid {
		t.Fatal("default merge overwrote an existing key or imported the wrong provider")
	}
	in["Replace"] = true
	if post() != 200 || dst.Config.key("a").Secret != "rotated" || !dst.Config.key("a").Paid || dst.Config.key("b").Priority != 10 || dst.Health["key/a"].Invalid || !dst.Health["key/b"].Invalid || len(dst.Pins) != 0 {
		t.Fatal("replacement must only reset rotated credentials")
	}
	if dst.Spent["dev"] != 1 || dst.lookup(digest(agents["dev"])).ID != "dev" || !dst.Config.AllowPaid || encode(dst.Config.Models) != originalModels {
		t.Fatal("destination settings changed")
	}
}

func TestCredentialImportRejected(t *testing.T) {
	src, _, owner := setup(t)
	dst, _, admin := setup(t)
	in := downloadCredentials(t, src, owner, "")
	file, code := in["File"].(string), in["Code"].(string)
	before := encode(dst.State)
	reject := func(file, code string) {
		t.Helper()
		body := encode(map[string]any{"File": file, "Code": code, "Revision": dst.Revision, "Apply": true, "Replace": true})
		w := call(dst.admin(), "POST", importPath, admin, body)
		if w.Code != 400 || strings.Contains(w.Body.String(), code) || strings.Contains(w.Body.String(), "secret-") || encode(dst.State) != before {
			t.Fatal("bad input must fail without changing state or disclosing secrets")
		}
	}
	reject(file, token())
	reject("unrecognized", code)
	reject(file[:len(file)-4], code)
	reject(strings.Replace(file, "v1.", "v2.", 1), code)
	src.Config.Providers[0].URL = "https://different.invalid"
	reject(downloadCredentialsFile(t, src, owner))
	src.Config.Providers[0].URL = dst.Config.Providers[0].URL
	src.Config.Providers = append(src.Config.Providers, Provider{ID: "other", URL: "https://other.invalid"})
	src.Config.Keys[1].Provider = "other"
	reject(downloadCredentialsFile(t, src, owner))
	src.Config.Keys[1].Provider = "missing"
	reject(downloadCredentialsFile(t, src, owner))
}

func downloadCredentialsFile(t *testing.T, src *App, owner string) (string, string) {
	t.Helper()
	in := downloadCredentials(t, src, owner, "")
	return in["File"].(string), in["Code"].(string)
}
