package location

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"wgui/internal/store"
)

// RouterError is the router, or the way to it, being the problem, in words for
// whoever has to fix it. It never contains the token.
type RouterError struct{ Msg string }

func (e *RouterError) Error() string { return e.Msg }

// ErrBadAddress is what ParseURL says of something that is not a router's address.
var ErrBadAddress = errors.New("that is not an address I can use: write it as http://127.0.0.1:8080 or https://router.example.com")

// ParseURL checks the address of a router and returns it without a trailing
// slash. Credentials in the address are refused: the token goes in a header, and
// a password in a URL would end up in logs.
func ParseURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", ErrBadAddress
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// router is a client for mini-net-man's address-list API.
type router struct {
	base  string
	token string
	http  *http.Client
}

func newRouter(c store.LocationConnection) *router {
	return &router{
		base:  c.URL,
		token: c.Token,
		http: &http.Client{
			Timeout: 30 * time.Second,
			// A redirect is where a header meant for one place ends up at another,
			// so none is followed: the answer is reported as it is.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport: &http.Transport{
				// The router is on this machine or this network: a proxy set for
				// reaching the internet is not the way there.
				Proxy:                 nil,
				TLSClientConfig:       &tls.Config{InsecureSkipVerify: c.Insecure},
				TLSHandshakeTimeout:   10 * time.Second,
				ResponseHeaderTimeout: 20 * time.Second,
			},
		},
	}
}

// maxAnswer bounds what is read back. The lists can hold a pasted blocklist of
// hundreds of thousands of rows, so it is generous, but not unlimited.
const maxAnswer = 128 << 20

func (r *router) call(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, r.base+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	res, err := r.http.Do(req)
	if err != nil {
		return r.unreachable(err)
	}
	defer res.Body.Close()

	if res.StatusCode >= 200 && res.StatusCode < 300 {
		if out == nil {
			return nil
		}
		if err := json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(out); err != nil {
			return &RouterError{Msg: "mini-net-man's answer was not what its API documents; is this address really its panel?"}
		}
		return nil
	}

	var apiErr struct {
		Error string `json:"error"`
	}
	json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&apiErr)
	return r.refused(res, apiErr.Error)
}

func (r *router) unreachable(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		return &RouterError{Msg: "mini-net-man did not answer in time. It drops connections from addresses that are not in its Allowed client IPs, so add this server's there."}
	}
	return &RouterError{Msg: "Could not reach mini-net-man at " + r.base + ": " + err.Error() + ". Check the address, and that this server's address is in its Allowed client IPs."}
}

func (r *router) refused(res *http.Response, said string) error {
	switch {
	case res.StatusCode >= 300 && res.StatusCode < 400:
		return &RouterError{Msg: "mini-net-man answered with a redirect to " + res.Header.Get("Location") +
			". Use that address instead: the token is not sent along a redirect."}
	case res.StatusCode == http.StatusUnauthorized:
		return &RouterError{Msg: "mini-net-man rejected the token. Make a new one in its Settings → API tokens."}
	case res.StatusCode == http.StatusForbidden:
		if said == "" {
			said = "forbidden"
		}
		return &RouterError{Msg: "mini-net-man refused: " + said + ". wgui needs a token that can change address lists, not a read-only one."}
	case res.StatusCode == http.StatusTooManyRequests:
		return &RouterError{Msg: "mini-net-man has locked this server out for a minute after too many wrong tokens. It will retry."}
	}
	if said == "" {
		said = http.StatusText(res.StatusCode)
	}
	return &RouterError{Msg: fmt.Sprintf("mini-net-man answered %d: %s", res.StatusCode, said)}
}

func (r *router) entries(ctx context.Context) ([]entry, error) {
	var out []entry
	err := r.call(ctx, http.MethodGet, "/api/address-lists", nil, &out)
	return out, err
}

func (r *router) add(ctx context.Context, a addition) error {
	return r.call(ctx, http.MethodPost, "/api/address-lists",
		entry{List: a.list, Address: a.address, Comment: a.comment}, nil)
}

// remove deletes entries by id, a batch at a time so the router updates its
// kernel state once for each rather than once for every entry.
func (r *router) remove(ctx context.Context, ids []string) error {
	const batch = 500
	for start := 0; start < len(ids); start += batch {
		chunk := ids[start:min(start+batch, len(ids))]
		err := r.call(ctx, http.MethodPost, "/api/address-lists/delete", map[string]any{"ids": chunk}, nil)
		var re *RouterError
		// None of them existing any more is what was wanted.
		if errors.As(err, &re) && strings.HasPrefix(re.Msg, "mini-net-man answered 404") {
			continue
		}
		if err != nil {
			return err
		}
	}
	return nil
}
