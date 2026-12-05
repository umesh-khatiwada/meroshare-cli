package meroshare

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New(srv.URL)
}

func TestCapitals(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/capital/" {
			t.Errorf("got %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Origin"); got != origin {
			t.Errorf("Origin = %q", got)
		}
		if got := r.Header.Get("Authorization"); got != "null" {
			t.Errorf("Authorization = %q, want null", got)
		}
		_, _ = w.Write([]byte(`[{"code":"13700","id":174,"name":"TEST CAPITAL"}]`))
	})
	caps, err := c.Capitals(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(caps) != 1 || caps[0] != (Capital{ID: 174, Code: "13700", Name: "TEST CAPITAL"}) {
		t.Fatalf("caps = %+v", caps)
	}
}

func TestCapitalsMalformed(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`not json`))
	})
	if _, err := c.Capitals(context.Background()); err == nil {
		t.Fatal("expected decode error")
	}
}

func TestLoginSuccess(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/auth/" {
			t.Errorf("got %s %s", r.Method, r.URL.Path)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type = %q", ct)
		}
		var body struct {
			ClientID int    `json:"clientId"`
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.ClientID != 174 || body.Username != "00000000" || body.Password != "secret" {
			t.Errorf("body = %+v", body)
		}
		w.Header().Set("Authorization", "tok-123")
		_, _ = w.Write([]byte(`{"message":"Log in successful.","statusCode":200}`))
	})
	res, err := c.Login(context.Background(), 174, "00000000", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if c.Token != "tok-123" || res.Message != "Log in successful." {
		t.Fatalf("token=%q res=%+v", c.Token, res)
	}
}

func TestLoginFailures(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		token   string
		body    string
		wantMsg string
	}{
		{"bad credentials", 401, "", `{"message":"Invalid username or password"}`, "Invalid username or password"},
		{"missing token", 200, "", `{"message":"ok"}`, "did not return a session token"},
		{"null token", 200, "null", `{"message":"ok"}`, "did not return a session token"},
		{"password expired", 200, "tok", `{"passwordExpired":true}`, "password must be changed"},
		{"account expired", 200, "tok", `{"accountExpired":true}`, "account has expired"},
		{"demat expired", 200, "tok", `{"dematExpired":true}`, "demat account has expired"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
				if tc.token != "" {
					w.Header().Set("Authorization", tc.token)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})
			_, err := c.Login(context.Background(), 1, "00000000", "secret")
			if err == nil || !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("err = %v, want containing %q", err, tc.wantMsg)
			}
			if c.Token != "" {
				t.Fatalf("token should not be set, got %q", c.Token)
			}
		})
	}
}

func TestOwnDetail(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ownDetail/" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "tok" {
			t.Errorf("Authorization = %q", got)
		}
		_, _ = w.Write([]byte(`{"name":"Test User","boid":"1301000000000000","demat":"1301000000000000"}`))
	})
	c.Token = "tok"
	d, err := c.OwnDetail(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "Test User" || d.BOID != "1301000000000000" {
		t.Fatalf("detail = %+v", d)
	}
}

func TestOwnDetailUnauthorized(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	c.Token = "expired"
	_, err := c.OwnDetail(context.Background())
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("err = %v, want ErrUnauthorized", err)
	}
}

func TestAuthedCallWithoutToken(t *testing.T) {
	called := false
	c := newTestClient(t, func(http.ResponseWriter, *http.Request) { called = true })
	if _, err := c.OwnDetail(context.Background()); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("err = %v", err)
	}
	if called {
		t.Fatal("request should not be sent without a token")
	}
}

func TestLogout(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth/logout/" || r.Header.Get("Authorization") != "tok" {
			t.Errorf("got %s auth=%q", r.URL.Path, r.Header.Get("Authorization"))
		}
		w.WriteHeader(http.StatusNoContent)
	})
	c.Token = "tok"
	if err := c.Logout(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestLogoutServerError(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	c.Token = "tok"
	var apiErr *APIError
	if err := c.Logout(context.Background()); !errors.As(err, &apiErr) || apiErr.StatusCode != 500 {
		t.Fatalf("err = %v", err)
	}
}

// Regression: MeroShare answers some writes (changePassword/) with HTTP 202 and
// an empty body. Any 2xx is success, even when a JSON result was expected.
func TestDoAcceptsEmpty2xxBody(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	})
	c.Token = "tok"
	var out struct {
		Message string `json:"message"`
	}
	if _, err := c.do(context.Background(), http.MethodPost, "x/", map[string]string{"a": "b"}, &out, true); err != nil {
		t.Fatalf("202 with empty body: %v", err)
	}
}

func TestDoBytesReturnsRawBody(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "tok" {
			t.Errorf("missing token")
		}
		_, _ = w.Write([]byte("%PDF-1.4 fake"))
	})
	c.Token = "tok"
	b, _, err := c.doBytes(context.Background(), http.MethodGet, "prospectus/1", nil)
	if err != nil || string(b) != "%PDF-1.4 fake" {
		t.Fatalf("got %q, %v", b, err)
	}
	c2 := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"not found"}`))
	})
	c2.Token = "tok"
	if _, _, err := c2.doBytes(context.Background(), http.MethodGet, "prospectus/1", nil); err == nil {
		t.Fatal("want error on 404")
	}
}
