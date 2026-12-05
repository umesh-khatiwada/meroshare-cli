// Package meroshare is a minimal client for the CDSC MeroShare web backend
// (https://webbackend.cdsc.com.np/api/meroShare/).
package meroshare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultBaseURL is the production MeroShare API root.
const DefaultBaseURL = "https://webbackend.cdsc.com.np/api/meroShare/"

const (
	origin    = "https://meroshare.cdsc.com.np"
	userAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36"
)

// ErrUnauthorized is returned when the server rejects the session token.
var ErrUnauthorized = errors.New("unauthorized")

// APIError is a non-2xx response from the MeroShare backend.
type APIError struct {
	StatusCode int
	Message    string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("meroshare: %s (HTTP %d)", e.Message, e.StatusCode)
	}
	return fmt.Sprintf("meroshare: HTTP %d", e.StatusCode)
}

// Unwrap lets callers use errors.Is(err, ErrUnauthorized).
func (e *APIError) Unwrap() error {
	if e.StatusCode == http.StatusUnauthorized {
		return ErrUnauthorized
	}
	return nil
}

// Client talks to the MeroShare backend. The zero value is not usable; use New.
type Client struct {
	BaseURL string
	HTTP    *http.Client
	// Token is the value of the Authorization header obtained from Login.
	Token string
}

// New returns a Client for baseURL (DefaultBaseURL if empty) with a 15s timeout.
func New(baseURL string) *Client {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	if !strings.HasSuffix(baseURL, "/") {
		baseURL += "/"
	}
	return &Client{BaseURL: baseURL, HTTP: &http.Client{Timeout: 15 * time.Second}}
}

// Capital is a depository participant (DP) that users log in through.
type Capital struct {
	ID   int    `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
}

// LoginResult is the body returned by a successful auth request.
type LoginResult struct {
	PasswordExpired bool   `json:"passwordExpired"`
	AccountExpired  bool   `json:"accountExpired"`
	DematExpired    bool   `json:"dematExpired"`
	ChangePassword  bool   `json:"changePassword"`
	Message         string `json:"message"`
}

// OwnDetail is the logged-in user's profile.
type OwnDetail struct {
	Name           string `json:"name"`
	Username       string `json:"username"`
	Demat          string `json:"demat"`
	BOID           string `json:"boid"`
	ClientCode     string `json:"clientCode"`
	Email          string `json:"email"`
	Contact        string `json:"contact"`
	DematExpiry    string `json:"dematExpiryDate"`
	PasswordExpiry string `json:"passwordExpiryDate"`
}

// Capitals lists all depository participants. It does not require a session.
func (c *Client) Capitals(ctx context.Context) ([]Capital, error) {
	var out []Capital
	if _, err := c.do(ctx, http.MethodGet, "capital/", nil, &out, false); err != nil {
		return nil, fmt.Errorf("list depository participants: %w", err)
	}
	return out, nil
}

// Login authenticates and stores the returned token on c.Token.
func (c *Client) Login(ctx context.Context, clientID int, username, password string) (*LoginResult, error) {
	body := map[string]any{"clientId": clientID, "username": username, "password": password}
	var res LoginResult
	hdr, err := c.do(ctx, http.MethodPost, "auth/", body, &res, false)
	if err != nil {
		return nil, fmt.Errorf("login: %w", err)
	}
	switch {
	case res.AccountExpired:
		return nil, errors.New("login: account has expired; renew it on meroshare.cdsc.com.np")
	case res.DematExpired:
		return nil, errors.New("login: demat account has expired; contact your DP")
	case res.PasswordExpired || res.ChangePassword:
		return nil, errors.New("login: password must be changed; log in on meroshare.cdsc.com.np to update it")
	}
	token := strings.TrimSpace(hdr.Get("Authorization"))
	if token == "" || token == "null" {
		return nil, errors.New("login: server did not return a session token")
	}
	c.Token = token
	return &res, nil
}

// OwnDetail returns the profile of the logged-in user.
func (c *Client) OwnDetail(ctx context.Context) (*OwnDetail, error) {
	var out OwnDetail
	if _, err := c.do(ctx, http.MethodGet, "ownDetail/", nil, &out, true); err != nil {
		return nil, fmt.Errorf("fetch profile: %w", err)
	}
	return &out, nil
}

// Logout invalidates the session token on the server.
func (c *Client) Logout(ctx context.Context) error {
	if _, err := c.do(ctx, http.MethodGet, "auth/logout/", nil, nil, true); err != nil {
		return fmt.Errorf("logout: %w", err)
	}
	return nil
}

func (c *Client) do(ctx context.Context, method, path string, in, out any, auth bool) (http.Header, error) {
	raw, hdr, err := c.send(ctx, method, path, in, auth)
	if err != nil {
		return nil, err
	}
	// Some endpoints answer 2xx with an empty body (e.g. HTTP 202 from
	// changePassword/), which is still a success.
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return nil, fmt.Errorf("decode response: %w", err)
		}
	}
	return hdr, nil
}

// doBytes performs a request and returns the raw response body, for endpoints
// that return files (PDF / CSV reports, prospectuses).
func (c *Client) doBytes(ctx context.Context, method, path string, in any) ([]byte, http.Header, error) {
	return c.send(ctx, method, path, in, true)
}

// maxBody caps how much of a response is read (reports and prospectuses can be a few MB).
const maxBody = 64 << 20

// send builds and executes one request. Any 2xx status is success; anything
// else becomes an *APIError carrying the server's "message" when present.
func (c *Client) send(ctx context.Context, method, path string, in any, auth bool) ([]byte, http.Header, error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, nil, err
		}
		body = bytes.NewReader(b)
	}
	baseURL := c.BaseURL
	if !strings.HasSuffix(baseURL, "/") {
		baseURL += "/" // ResolveReference drops the last segment otherwise
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid base URL: %w", err)
	}
	ref, err := url.Parse(path)
	if err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, base.ResolveReference(ref).String(), body)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Origin", origin)
	req.Header.Set("Referer", origin+"/")
	req.Header.Set("User-Agent", userAgent)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth {
		if c.Token == "" {
			return nil, nil, &APIError{StatusCode: http.StatusUnauthorized, Message: "not logged in"}
		}
		req.Header.Set("Authorization", c.Token)
	} else {
		req.Header.Set("Authorization", "null")
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e)
		return nil, nil, &APIError{StatusCode: resp.StatusCode, Message: e.Message}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, nil, fmt.Errorf("read response: %w", err)
	}
	return raw, resp.Header, nil
}
