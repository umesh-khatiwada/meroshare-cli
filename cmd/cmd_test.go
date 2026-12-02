package cmd

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"meroshare-cli/internal/session"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// run executes the CLI against a fake backend with an isolated config dir.
func run(t *testing.T, h http.HandlerFunc, args ...string) (string, string, error) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	t.Setenv(EnvAPIURL, srv.URL)
	if os.Getenv(session.EnvConfigDir) == "" {
		t.Fatal("test must set " + session.EnvConfigDir)
	}
	var out, errOut bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&errOut)
	rootCmd.SetIn(strings.NewReader(""))
	rootCmd.SetArgs(args)
	t.Cleanup(resetFlags)
	err := rootCmd.ExecuteContext(context.Background())
	return out.String(), errOut.String(), err
}

func TestLoginWhoamiLogout(t *testing.T) {
	t.Setenv(session.EnvConfigDir, t.TempDir())
	t.Setenv(EnvPassword, "secret")
	loggedOut := false
	h := func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/capital/":
			_, _ = w.Write([]byte(`[{"code":"13700","id":174,"name":"ALPHA CAPITAL LIMITED"}]`))
		case "/auth/":
			w.Header().Set("Authorization", "tok")
			_, _ = w.Write([]byte(`{"message":"ok"}`))
		case "/ownDetail/":
			if r.Header.Get("Authorization") != "tok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"name":"Test User","boid":"1301000000000000"}`))
		case "/auth/logout/":
			loggedOut = true
		default:
			http.NotFound(w, r)
		}
	}

	if _, _, err := run(t, h, "login", "--dp", "13700", "-u", "00000000"); err != nil {
		t.Fatalf("login: %v", err)
	}
	out, _, err := run(t, h, "whoami", "--json")
	if err != nil || !strings.Contains(out, `"Test User"`) {
		t.Fatalf("whoami: %q %v", out, err)
	}
	if _, _, err := run(t, h, "logout"); err != nil || !loggedOut {
		t.Fatalf("logout: %v (server called: %v)", err, loggedOut)
	}
	if _, err := session.Load(); !errors.Is(err, session.ErrNoSession) {
		t.Fatalf("session should be deleted, got %v", err)
	}
}

func TestWhoamiExpiredSession(t *testing.T) {
	t.Setenv(session.EnvConfigDir, t.TempDir())
	if err := session.Save(&session.Session{Token: "old"}); err != nil {
		t.Fatal(err)
	}
	_, _, err := run(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}, "whoami")
	if err == nil || !strings.Contains(err.Error(), "session expired") {
		t.Fatalf("err = %v", err)
	}
}

func TestLogoutRemovesSessionOnServerError(t *testing.T) {
	t.Setenv(session.EnvConfigDir, t.TempDir())
	if err := session.Save(&session.Session{Token: "tok"}); err != nil {
		t.Fatal(err)
	}
	_, stderr, err := run(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}, "logout")
	if err != nil || !strings.Contains(stderr, "warning") {
		t.Fatalf("err = %v stderr = %q", err, stderr)
	}
	if _, err := session.Load(); !errors.Is(err, session.ErrNoSession) {
		t.Fatalf("session should be deleted, got %v", err)
	}
}

func TestLoginWithoutPasswordNonInteractive(t *testing.T) {
	t.Setenv(session.EnvConfigDir, t.TempDir())
	t.Setenv(EnvPassword, "")
	_, _, err := run(t, func(_ http.ResponseWriter, _ *http.Request) {
		t.Error("no request expected")
	}, "login", "--client-id", "174", "-u", "00000000")
	if err == nil || !strings.Contains(err.Error(), EnvPassword) {
		t.Fatalf("err = %v", err)
	}
}

func TestDPListJSONSearch(t *testing.T) {
	t.Setenv(session.EnvConfigDir, t.TempDir())
	out, _, err := run(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"code":"13700","id":174,"name":"ALPHA CAPITAL LIMITED"},{"code":"13200","id":128,"name":"BETA SECURITIES"}]`))
	}, "dp", "list", "--search", "beta", "--json")
	if err != nil || !strings.Contains(out, `"BETA SECURITIES"`) || strings.Contains(out, "ALPHA") {
		t.Fatalf("out = %q err = %v", out, err)
	}
}

// resetFlags restores every flag to its default so the shared rootCmd can be reused.
func resetFlags() {
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		c.Flags().VisitAll(func(f *pflag.Flag) {
			_ = f.Value.Set(f.DefValue)
			f.Changed = false
		})
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(rootCmd)
}
