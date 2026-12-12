// Package coordinator verifies one reviewed step against GitHub before asking the
// ledger to commit an observation. GitHub responses are evidence, not instructions.
package coordinator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const apiRoot = "https://api.github.com/repos/"
const maxArchive = 8 << 20

type Client struct{ http *http.Client }

func New() *Client { return NewWithTransport(nil) }

// NewWithTransport changes the transport, not the repository, API origin or
// authentication policy. Tests can route the fixed API origin to a fake server.
func NewWithTransport(rt http.RoundTripper) *Client {
	return &Client{http: &http.Client{Transport: rt, Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

type api struct {
	client      *Client
	ctx         context.Context
	root, token string
}

func (c *Client) session(ctx context.Context, repo string) (*api, error) {
	token := os.Getenv("GH_TOKEN")
	if token == "" {
		token = os.Getenv("GITHUB_TOKEN")
	}
	if token == "" {
		return nil, errors.New("GitHub access requires GH_TOKEN or GITHUB_TOKEN")
	}
	return &api{client: c, ctx: ctx, root: apiRoot + repo, token: token}, nil
}

func (a *api) request(method, path string, body any) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(a.ctx, method, a.root+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if reader != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.client.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GitHub %s %s: %w", method, path, err)
	}
	return resp, nil
}

func bounded(r io.Reader, n int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, n+1))
	if int64(len(b)) > n {
		return nil, errors.New("response exceeds size limit")
	}
	return b, err
}
func (a *api) json(method, path string, body, out any) error {
	resp, err := a.request(method, path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("GitHub %s %s: HTTP %d", method, path, resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	b, err := bounded(resp.Body, 32<<20)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

// GitHub returns either a bare array or a named array inside an envelope.
// Never use the first page or total_count as a proof of uniqueness.
func collection[T any](a *api, path, field string, q url.Values) ([]T, error) {
	if q == nil {
		q = url.Values{}
	}
	q.Set("per_page", "100")
	var all []T
	for page := 1; page <= 100; page++ {
		q.Set("page", strconv.Itoa(page))
		var raw json.RawMessage
		if err := a.json("GET", path+"?"+q.Encode(), nil, &raw); err != nil {
			return nil, err
		}
		if field != "" {
			var env map[string]json.RawMessage
			if err := json.Unmarshal(raw, &env); err != nil {
				return nil, err
			}
			raw = env[field]
		}
		var items []T
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, err
		}
		if items == nil {
			return nil, errors.New("missing GitHub collection")
		}
		all = append(all, items...)
		if len(items) < 100 {
			return all, nil
		}
	}
	return nil, errors.New("GitHub collection exceeds pagination bound")
}

func (a *api) archive(id int64) ([]byte, error) {
	resp, err := a.request("GET", fmt.Sprintf("/actions/artifacts/%d/zip", id), nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusFound {
		loc, err := resp.Location()
		resp.Body.Close()
		if err != nil || loc.Scheme != "https" || loc.Host == "" || loc.User != nil {
			return nil, errors.New("invalid artifact download redirect")
		}
		host := strings.ToLower(loc.Hostname())
		if !(strings.HasSuffix(host, ".blob.core.windows.net") || strings.HasSuffix(host, ".githubusercontent.com")) {
			return nil, errors.New("unexpected artifact download host")
		}
		// Signed download URL: no API token, and never return it in error text.
		req, err := http.NewRequestWithContext(a.ctx, "GET", loc.String(), nil)
		if err != nil {
			return nil, errors.New("invalid artifact download URL")
		}
		resp, err = a.client.http.Do(req)
		if err != nil {
			return nil, errors.New("artifact download failed")
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("artifact download: HTTP %d", resp.StatusCode)
	}
	return bounded(resp.Body, maxArchive)
}
