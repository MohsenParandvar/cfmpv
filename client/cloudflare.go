package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"time"

	"cfmpv/worker"
)

const (
	cloudflareAPI = "https://api.cloudflare.com/client/v4"
	scriptName    = "cfmpv-sync"
	migrationTag  = "v1" // must match wrangler.toml
)

// cloudflare is the small part of the Cloudflare API needed to deploy the Worker.
type cloudflare struct {
	base  string
	token string
	http  *http.Client
}

func newCloudflare(token string) *cloudflare {
	return &cloudflare{base: cloudflareAPI, token: token, http: &http.Client{Timeout: 30 * time.Second}}
}

type cfAccount struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (c *cloudflare) call(ctx context.Context, method, path, contentType string, body io.Reader, result any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("could not reach Cloudflare: %w", err)
	}
	defer res.Body.Close()

	var reply struct {
		Success bool `json:"success"`
		Errors  []struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&reply); err != nil {
		return fmt.Errorf("unexpected reply from Cloudflare (%s)", res.Status)
	}
	if !reply.Success {
		var msgs []string
		for _, e := range reply.Errors {
			msgs = append(msgs, fmt.Sprintf("%s (code %d)", e.Message, e.Code))
		}
		return fmt.Errorf("Cloudflare: %s %s", res.Status, strings.Join(msgs, "; "))
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal(reply.Result, result)
}

func (c *cloudflare) accounts(ctx context.Context) ([]cfAccount, error) {
	var list []cfAccount
	if err := c.call(ctx, http.MethodGet, "/accounts", "", nil, &list); err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errors.New("this login gives access to no Cloudflare account")
	}
	return list, nil
}

// deploy uploads the embedded Worker and returns its public URL. It can be run
// again to update an existing deployment.
func (c *cloudflare) deploy(ctx context.Context, accountID string) (string, error) {
	root := "/accounts/" + accountID + "/workers"

	// Check the address first, so nothing is uploaded that cannot be reached.
	var sub struct {
		Subdomain string `json:"subdomain"`
	}
	if err := c.call(ctx, http.MethodGet, root+"/subdomain", "", nil, &sub); err != nil || sub.Subdomain == "" {
		if err == nil {
			err = errors.New("no subdomain")
		}
		return "", fmt.Errorf("your account needs a workers.dev subdomain: open "+
			"https://dash.cloudflare.com/%s/workers-and-pages once, then try again (%w)", accountID, err)
	}

	var scripts []struct {
		ID  string `json:"id"`
		Tag string `json:"migration_tag"`
	}
	if err := c.call(ctx, http.MethodGet, root+"/scripts", "", nil, &scripts); err != nil {
		return "", err
	}
	migrate := true
	for _, s := range scripts {
		if s.ID == scriptName && s.Tag == migrationTag {
			migrate = false // the Durable Object class already exists
		}
	}

	body, contentType, err := uploadBody(migrate)
	if err != nil {
		return "", err
	}
	script := root + "/scripts/" + scriptName
	if err := c.call(ctx, http.MethodPut, script, contentType, body, nil); err != nil {
		return "", err
	}
	if err := c.call(ctx, http.MethodPost, script+"/subdomain", "application/json",
		strings.NewReader(`{"enabled":true}`), nil); err != nil {
		return "", err
	}
	return "https://" + scriptName + "." + sub.Subdomain + ".workers.dev", nil
}

func uploadBody(migrate bool) (io.Reader, string, error) {
	metadata := map[string]any{
		"main_module":        "index.js",
		"compatibility_date": worker.CompatibilityDate,
		"bindings": []map[string]string{
			{"type": "durable_object_namespace", "name": "ROOMS", "class_name": "RoomDO"},
		},
	}
	if migrate {
		metadata["migrations"] = map[string]any{"new_tag": migrationTag, "new_sqlite_classes": []string{"RoomDO"}}
	}
	meta, err := json.Marshal(metadata)
	if err != nil {
		return nil, "", err
	}

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, part := range []struct {
		name, contentType string
		data              []byte
	}{
		{"metadata", "application/json", meta},
		{"index.js", "application/javascript+module", worker.Script},
		{"index.html", "text/plain", worker.Page},
	} {
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, part.name, part.name))
		h.Set("Content-Type", part.contentType)
		pw, err := w.CreatePart(h)
		if err != nil {
			return nil, "", err
		}
		if _, err := pw.Write(part.data); err != nil {
			return nil, "", err
		}
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return &buf, w.FormDataContentType(), nil
}

// waitOnline polls a fresh deployment until it answers; new addresses take a
// moment to become reachable.
func waitOnline(ctx context.Context, url string) bool {
	client := &http.Client{Timeout: 5 * time.Second}
	for range 20 {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/health", nil)
		if err != nil {
			return false
		}
		if res, err := client.Do(req); err == nil {
			body, _ := io.ReadAll(io.LimitReader(res.Body, 16))
			res.Body.Close()
			if string(body) == "cfmpv" {
				return true
			}
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(2 * time.Second):
		}
	}
	return false
}
