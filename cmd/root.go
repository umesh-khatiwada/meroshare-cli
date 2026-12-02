// Package cmd wires the meroshare-cli commands.
package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"

	"meroshare-cli/internal/meroshare"
	"meroshare-cli/internal/session"

	"github.com/spf13/cobra"
)

// EnvAPIURL overrides the MeroShare API base URL (useful for testing).
const EnvAPIURL = "MEROSHARE_API_URL"

// version is set at build time via -ldflags "-X meroshare-cli/cmd.version=...".
var version = "dev"

var rootCmd = &cobra.Command{
	Version:       version,
	Use:           "meroshare-cli",
	Short:         "Command-line client for CDSC MeroShare",
	Long:          "meroshare-cli talks to the CDSC MeroShare backend (meroshare.cdsc.com.np):\nlist depository participants, log in, and view your account.",
	SilenceUsage:  true,
	SilenceErrors: true,
}

// Execute runs the root command and exits non-zero on failure.
func Execute() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	// After the first Ctrl-C cancels ctx, restore default handling so a second
	// Ctrl-C (e.g. at the password prompt) terminates the process.
	go func() { <-ctx.Done(); stop() }()
	err := rootCmd.ExecuteContext(ctx)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func newClient() *meroshare.Client {
	return meroshare.New(os.Getenv(EnvAPIURL))
}

// authedClient returns a client carrying the stored session token.
func authedClient() (*meroshare.Client, *session.Session, error) {
	s, err := session.Load()
	if errors.Is(err, session.ErrNoSession) {
		return nil, nil, errors.New("not logged in; run `meroshare-cli login`")
	}
	if err != nil {
		return nil, nil, err
	}
	c := newClient()
	c.Token = s.Token
	return c, s, nil
}

// sessionErr turns an auth failure into an actionable message.
func sessionErr(err error) error {
	if errors.Is(err, meroshare.ErrUnauthorized) {
		return errors.New("session expired or invalid; run `meroshare-cli login`")
	}
	return err
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
