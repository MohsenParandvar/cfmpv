package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// A stand-in for the Cloudflare API that records what deploy uploads.
func TestDeploy(t *testing.T) {
	var deployed bool
	var metadata map[string]any
	parts := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var result any = map[string]any{}
		switch r.Method + " " + r.URL.Path {
		case "GET /accounts/acc/workers/subdomain":
			result = map[string]string{"subdomain": "me"}
		case "GET /accounts/acc/workers/scripts":
			list := []map[string]string{}
			if deployed {
				list = append(list, map[string]string{"id": scriptName, "migration_tag": migrationTag})
			}
			result = list
		case "PUT /accounts/acc/workers/scripts/cfmpv-sync":
			mr, err := r.MultipartReader()
			if err != nil {
				t.Error(err)
				return
			}
			for {
				p, err := mr.NextPart()
				if err != nil {
					break
				}
				b, _ := io.ReadAll(p)
				parts[p.FormName()] = p.Header.Get("Content-Type")
				if p.FormName() == "metadata" {
					metadata = map[string]any{}
					_ = json.Unmarshal(b, &metadata)
				}
			}
			deployed = true
		case "POST /accounts/acc/workers/scripts/cfmpv-sync/subdomain":
		default:
			t.Error("unexpected", r.Method, r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": result})
	}))
	defer srv.Close()
	api := newCloudflare("token")
	api.base = srv.URL

	for i, wantMigration := range []bool{true, false} {
		got, err := api.deploy(context.Background(), "acc")
		if err != nil || got != "https://cfmpv-sync.me.workers.dev" {
			t.Fatal(got, err)
		}
		if _, has := metadata["migrations"]; has != wantMigration {
			t.Fatalf("run %d: migrations present = %v", i, has)
		}
	}
	if len(parts) != 3 || parts["index.js"] != "application/javascript+module" {
		t.Fatal(parts)
	}
}

func TestOAuthLogin(t *testing.T) {
	var challenge string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
		if r.PostFormValue("code") != "abc" || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"access_token":"secret"}`)
	}))
	defer srv.Close()
	defer func(old string) { oauthBase = old }(oauthBase)
	oauthBase = srv.URL

	// The fake browser approves at once and follows the redirect.
	browser := func(u *url.URL) error {
		q := u.Query()
		challenge = q.Get("code_challenge")
		if q.Get("redirect_uri") != oauthRedirect || !strings.Contains(q.Get("scope"), "workers-scripts.write") {
			t.Error("bad authorization URL", u)
		}
		go func() {
			for _, state := range []string{"forged", q.Get("state")} {
				if res, err := http.Get(oauthRedirect + "?code=abc&state=" + state); err == nil {
					res.Body.Close()
				}
			}
		}()
		return nil
	}
	token, err := oauthLogin(context.Background(), "id", browser)
	if err != nil || token != "secret" {
		t.Fatal(token, err)
	}
}
