// Package account holds the change-password and change-PIN workflows shared
// by the CLI and the MCP server: policy validation, password generation, the
// pending-password file, and sending each change exactly once.
//
// Safety rule: whenever a new password is not typed by a human (generated, or
// taken from the environment), it is written to an owner-only file BEFORE the
// change request is sent, and that file is never deleted by this package. A
// lost password after a successful change locks the user out.
package account

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"meroshare-cli/internal/meroshare"
	"meroshare-cli/internal/session"
)

// GeneratedLength is the length of generated passwords (the live maximum).
const GeneratedLength = 15

// Outcome statuses.
const (
	StatusChanged = "changed"
	StatusUnknown = "unknown"
)

// KnownPolicy is the policy observed on the live service (length 4-15, at
// least 3 lowercase letters). It is used when the server's policy cannot be
// fetched.
var KnownPolicy = []meroshare.PasswordPolicy{
	{Label: "Minimum Length", Desc: "password.min.length", Value: "4"},
	{Label: "Maximum Length", Desc: "password.max.length", Value: "15"},
	{Label: "Lowercase", Desc: "password.lowercase", Value: "3", RegularExpression: "[a-z]", LengthType: "MIN"},
}

// ValidatePassword checks pw against policies the same way the MeroShare web
// app does and returns the first violated rule. Rules whose regular
// expression Go cannot compile are skipped (the server still enforces them).
func ValidatePassword(pw string, policies []meroshare.PasswordPolicy) error {
	if pw == "" {
		return errors.New("password is empty")
	}
	n := len([]rune(pw))
	for _, p := range policies {
		v := p.IntValue()
		if v == 0 {
			continue
		}
		if p.RegularExpression == "" {
			switch p.Desc {
			case "password.max.length":
				if n > v {
					return policyErr(p)
				}
			case "password.min.length":
				if n < v {
					return policyErr(p)
				}
			}
			continue
		}
		re, err := regexp.Compile(p.RegularExpression)
		if err != nil {
			continue
		}
		count := len(re.FindAllStringIndex(pw, -1))
		switch {
		case count == 0:
			return policyErr(p)
		case p.LengthType == "MAX" && count > v,
			p.LengthType == "MIN" && count < v,
			p.LengthType == "FIX" && count != v:
			return policyErr(p)
		}
	}
	return nil
}

func policyErr(p meroshare.PasswordPolicy) error {
	t := p.Text()
	if t == "" {
		t = p.Label
	}
	return fmt.Errorf("password does not meet policy: %s", t)
}

const (
	lowerChars  = "abcdefghijkmnopqrstuvwxyz" // no l
	upperChars  = "ABCDEFGHJKLMNPQRSTUVWXYZ"  // no I, O
	digitChars  = "23456789"                  // no 0, 1
	symbolChars = "@#$%&*!?"
)

// GeneratePassword returns a random password of GeneratedLength (clamped to
// the policy's length bounds) built with crypto/rand from upper- and
// lower-case letters (at least 3 lowercase) and digits, adding symbols only if
// the policy cannot be met without them. It errors if no candidate satisfies
// policies.
func GeneratePassword(policies []meroshare.PasswordPolicy) (string, error) {
	length := GeneratedLength
	for _, p := range policies {
		v := p.IntValue()
		if v <= 0 || p.RegularExpression != "" {
			continue
		}
		if p.Desc == "password.max.length" && length > v {
			length = v
		}
		if p.Desc == "password.min.length" && length < v {
			length = v
		}
	}
	for _, withSymbols := range []bool{false, true} {
		for range 200 {
			pw, err := randomPassword(length, withSymbols)
			if err != nil {
				return "", err
			}
			if ValidatePassword(pw, policies) == nil {
				return pw, nil
			}
		}
	}
	return "", errors.New("could not generate a password that meets the policy; choose one yourself")
}

func randomPassword(length int, withSymbols bool) (string, error) {
	required := []string{lowerChars, lowerChars, lowerChars, upperChars, upperChars, digitChars, digitChars}
	all := lowerChars + upperChars + digitChars
	if withSymbols {
		required = append(required, symbolChars)
		all += symbolChars
	}
	if length < len(required) {
		required = required[:max(length, 0)]
	}
	out := make([]byte, 0, length)
	for _, set := range required {
		c, err := pick(set)
		if err != nil {
			return "", err
		}
		out = append(out, c)
	}
	for len(out) < length {
		c, err := pick(all)
		if err != nil {
			return "", err
		}
		out = append(out, c)
	}
	// Fisher-Yates shuffle so required characters are not at fixed positions.
	for i := len(out) - 1; i > 0; i-- {
		j, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return "", fmt.Errorf("generate password: %w", err)
		}
		out[i], out[j.Int64()] = out[j.Int64()], out[i]
	}
	return string(out), nil
}

func pick(set string) (byte, error) {
	i, err := rand.Int(rand.Reader, big.NewInt(int64(len(set))))
	if err != nil {
		return 0, fmt.Errorf("generate password: %w", err)
	}
	return set[i.Int64()], nil
}

var pinRe = regexp.MustCompile(`^[0-9]{4}$`)

// ValidatePIN checks that pin is exactly 4 digits.
func ValidatePIN(pin string) error {
	if !pinRe.MatchString(pin) {
		return errors.New("transaction PIN must be exactly 4 digits")
	}
	return nil
}

// PendingDir returns the directory pending-password files are written to
// (the config directory, $MEROSHARE_CONFIG_DIR or ~/.config/meroshare-cli).
func PendingDir() (string, error) {
	return session.Dir()
}

// PendingPasswordPath returns a new, not-yet-existing path for a pending
// password file in dir, named pending-password-<UTC timestamp>.
func PendingPasswordPath(dir string, now time.Time) string {
	base := filepath.Join(dir, "pending-password-"+now.UTC().Format("20060102T150405Z"))
	p := base
	for i := 2; ; i++ {
		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			return p
		}
		p = fmt.Sprintf("%s-%d", base, i)
	}
}

// WriteSecretFile writes secret (plus a newline) to path with mode 0600,
// creating the parent directory with mode 0700 if needed. It refuses to
// overwrite an existing file and syncs the file to disk before returning.
func WriteSecretFile(path, secret string) error {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create directory for %s: %w", path, err)
		}
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if _, err := f.WriteString(secret + "\n"); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// PasswordChanger is the API call used by ChangePassword.
type PasswordChanger interface {
	ChangePassword(ctx context.Context, oldPassword, newPassword string) error
}

// PINChanger is the API call used by ChangePIN.
type PINChanger interface {
	ChangeTransactionPIN(ctx context.Context, oldPIN, newPIN string) error
}

// PasswordChange describes one password change.
type PasswordChange struct {
	Old string
	New string
	// Policies to validate New against; nil means KnownPolicy.
	Policies []meroshare.PasswordPolicy
	// SaveTo, when set, is where New is written (0600, must not exist)
	// before the request is sent. Required when New was not typed by a human.
	SaveTo string
}

// Outcome is the result of a change that was sent.
type Outcome struct {
	Status  string `json:"status"`
	Message string `json:"message"`
	// SavedTo is the file holding the new password, if one was written.
	SavedTo string `json:"savedTo,omitempty"`
}

// ChangePassword validates the request, writes the new password to SaveTo
// (if set) and then sends the change exactly once. A rejection is returned
// as an error; an ambiguous result (network error, timeout, 5xx) is an
// Outcome with StatusUnknown, never an error, and must not be retried.
func ChangePassword(ctx context.Context, c PasswordChanger, req PasswordChange) (*Outcome, error) {
	if req.Old == "" || req.New == "" {
		return nil, errors.New("old and new password are required")
	}
	if req.Old == req.New {
		return nil, errors.New("new password must differ from the old one")
	}
	policies := req.Policies
	if policies == nil {
		policies = KnownPolicy
	}
	if err := ValidatePassword(req.New, policies); err != nil {
		return nil, err
	}
	if req.SaveTo != "" {
		if err := WriteSecretFile(req.SaveTo, req.New); err != nil {
			return nil, fmt.Errorf("could not save the new password; nothing was changed: %w", err)
		}
	}
	secrets := []string{req.Old, req.New}
	err := c.ChangePassword(ctx, req.Old, req.New)
	if err == nil {
		return &Outcome{Status: StatusChanged, Message: "Password changed.", SavedTo: req.SaveTo}, nil
	}
	if rejected(err) {
		msg := "password change rejected: " + Redact(err.Error(), secrets...)
		if req.SaveTo != "" {
			msg += fmt.Sprintf(" (the unused new password is still in %s)", req.SaveTo)
		}
		return nil, &redactedError{msg: msg, cause: err}
	}
	msg := fmt.Sprintf("Result unknown (%s). Do NOT retry: check the password expiry date with `meroshare-cli whoami`, or try logging in with the new password.",
		Redact(err.Error(), secrets...))
	if req.SaveTo != "" {
		msg += " The new password is in " + req.SaveTo + "."
	}
	return &Outcome{Status: StatusUnknown, Message: msg, SavedTo: req.SaveTo}, nil
}

// ChangePIN validates both PINs and sends the change exactly once, with the
// same rejected / unknown semantics as ChangePassword.
func ChangePIN(ctx context.Context, c PINChanger, oldPIN, newPIN string) (*Outcome, error) {
	if err := ValidatePIN(oldPIN); err != nil {
		return nil, fmt.Errorf("current PIN: %w", err)
	}
	if err := ValidatePIN(newPIN); err != nil {
		return nil, fmt.Errorf("new PIN: %w", err)
	}
	if oldPIN == newPIN {
		return nil, errors.New("new PIN must differ from the current one")
	}
	err := c.ChangeTransactionPIN(ctx, oldPIN, newPIN)
	if err == nil {
		return &Outcome{Status: StatusChanged, Message: "Transaction PIN changed."}, nil
	}
	if rejected(err) {
		return nil, &redactedError{msg: "PIN change rejected: " + Redact(err.Error(), oldPIN, newPIN), cause: err}
	}
	return &Outcome{Status: StatusUnknown, Message: fmt.Sprintf(
		"Result unknown (%s). Do NOT retry; the new PIN may already be active. Try it on your next IPO application, or check on meroshare.cdsc.com.np.",
		Redact(err.Error(), oldPIN, newPIN))}, nil
}

// rejected reports whether err is a definite refusal by the server (4xx).
func rejected(err error) bool {
	var apiErr *meroshare.APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode >= 400 && apiErr.StatusCode < 500 &&
		apiErr.StatusCode != 408 && apiErr.StatusCode != 429
}

// redactedError carries a redacted message while keeping the cause available
// to errors.Is / errors.As (e.g. meroshare.ErrUnauthorized).
type redactedError struct {
	msg   string
	cause error
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.cause }

// Redact replaces every secret (non-empty) in msg with "****".
func Redact(msg string, secrets ...string) string {
	for _, s := range secrets {
		if s != "" {
			msg = strings.ReplaceAll(msg, s, "****")
		}
	}
	return msg
}
