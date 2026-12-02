<!--
Sync Impact Report
- Version change: 1.1.0 → 1.2.0 → 1.2.1 (PATCH: merged duplicate password bullet)
- Previous: 1.1.0 → 1.2.0 (MINOR: IPO apply / money-moving operations)
- Modified: I (internal/ipo layer), III (CRN/PIN, destructive MCP tools), Security
- Added: Money-moving operations rules
- Prior: 1.0.0 → 1.1.0 (MINOR: MCP server rules, CI/release gates)
- Modified: III (MCP tool rules), Development Workflow (CI + release)
- Prior: (none) → 1.0.0
- Added principles: I. Code Quality, II. Testing Standards, III. User Experience Consistency, IV. Performance Requirements
- Added sections: Security & Credentials, Development Workflow, Governance
- Templates requiring updates: none yet (.specify/templates not present)
- Follow-up TODOs: none
-->

# meroshare-cli Constitution

## Core Principles

### I. Code Quality

- All Go code MUST be `gofmt`-formatted and pass `go vet ./...` with zero findings.
- Packages are small and single-purpose: `cmd/` holds only Cobra wiring and
  presentation; API access lives in `internal/meroshare`; persistence lives in
  `internal/session`; multi-step workflows shared by the CLI and the MCP server
  (e.g. IPO apply) live in `internal/ipo`. Command code MUST NOT build HTTP
  requests directly, and MUST NOT duplicate workflow logic between `cmd/` and
  `internal/mcpserver`.
- Library packages (`internal/...`) MUST return errors (wrapped with `%w` and
  context) and MUST NOT print, log, or call `os.Exit`. Only `cmd/` decides
  how errors are shown and which exit code is used.
- Exported identifiers carry doc comments. No dead code, placeholder files, or
  commented-out blocks are merged.
- Dependencies are added only when the standard library cannot reasonably do
  the job; each new module must be justified in the PR description.

**Rationale**: a CLI that talks to a financial system must be easy to audit;
clear layering keeps the network surface reviewable in one place.

### II. Testing Standards

- Every MeroShare API call in `internal/meroshare` MUST have unit tests that
  cover the success path and at least one failure path (non-2xx status,
  malformed body, or missing token).
- Tests MUST use `net/http/httptest` servers. Tests MUST NOT reach the real
  MeroShare backend or any other network host.
- Tests MUST NOT read or write the user's real config directory; they set
  `MEROSHARE_CONFIG_DIR` to `t.TempDir()` via `t.Setenv`.
- Test fixtures use obviously fake credentials (e.g. `00000000`, `secret`).
  Real usernames, passwords, BOIDs, or tokens MUST NEVER be committed.
- `go test ./...` and `go vet ./...` MUST pass before merge; CI enforces this.
- Bug fixes include a regression test that fails before the fix.

**Rationale**: the upstream API is undocumented and can change; fast,
hermetic tests pin down the behaviour we depend on.

### III. User Experience Consistency

- Commands follow `meroshare-cli <noun|verb> [subcommand] [flags]` using
  Cobra, with lower-case, hyphenated flag names and a `Short` + `Example` on
  every command.
- Data goes to stdout; prompts, progress, and errors go to stderr.
- Success exits 0; any failure exits non-zero with a single-line, actionable
  message (e.g. "session expired, run `meroshare-cli login`").
- Every command that prints data supports `--json` for machine-readable output
  with stable field names.
- Passwords, the bank CRN and the transaction PIN MUST NOT be accepted as
  command-line flags or MCP tool arguments. CRN/PIN come from `MEROSHARE_CRN`
  / `MEROSHARE_TXN_PIN` or a hidden prompt when stdin is a terminal.
- Password order of precedence: `MEROSHARE_PASSWORD` env var → hidden
  interactive prompt when stdin is a terminal → clear error otherwise.
- Depository participants (DPs) can be referenced by DP code (e.g. `13700`),
  a unique part of the name, or the internal client id (`--client-id`).

- The MCP server (`cmd/meroshare-mcp`, logic in `internal/mcpserver`) reuses
  `internal/meroshare` and `internal/session`; it MUST NOT write anything to
  stdout except MCP protocol frames (diagnostics go to stderr).
- MCP tools MUST NOT take passwords or other secrets as arguments; credentials
  come from the server's environment or the shared session file. Tool errors
  are returned as tool results (`isError`), with actionable text.
- Destructive MCP tools (anything that moves money) MUST be registered only
  when the server env opts in (`MEROSHARE_MCP_ALLOW_APPLY=1`), MUST require a
  single-use, expiring, server-issued confirmation token from a preview tool,
  and MUST ask the user directly (input request / elicitation) when the client
  supports it.

**Rationale**: predictable behaviour makes the tool scriptable and safe to use
in shells and CI.

### IV. Performance Requirements

- All network calls use a single shared `http.Client` with a timeout
  (default 15s) and honour `context.Context` cancellation (Ctrl-C).
- A command makes the minimum number of requests needed; e.g. `login
  --client-id` does not fetch the DP list first.
- No work happens at import/`init` time beyond flag registration, so
  `meroshare-cli --help` performs zero network or disk I/O.
- Responses are decoded with streaming `json.Decoder`; bodies are always
  closed.

**Rationale**: the CLI is often used in short scripted bursts (e.g. IPO
windows) where the backend is slow; the client must not add to the load.

## Money-Moving Operations

- Every money-moving command has a side-effect-free preview (`--json` dry run
  or a preview tool) and, in the CLI, a typed confirmation unless `--yes`.
- Requests that move money are sent exactly once and are never retried
  automatically. An ambiguous outcome (timeout, network error, 5xx, unreadable
  reply) is reported as "unknown" with the status command to check, never as
  "failed".
- Eligibility is checked before sending: issue window (Nepal time), unit
  limits, existing application, and an unambiguous issue, bank and account.

## Security & Credentials

- The session token is stored at `$MEROSHARE_CONFIG_DIR/session.json`
  (default `os.UserConfigDir()/meroshare-cli`), directory mode 0700, file mode
  0600. Tokens, passwords, CRNs and transaction PINs MUST NOT appear in logs,
  errors, or output; server messages are redacted before being shown. Bank
  account numbers are shown only as the last four digits.
- `logout` removes the local session even if the server call fails.

## Development Workflow

- Work on feature branches; PRs require green CI (`.github/workflows/ci.yaml`):
  gofmt, `go mod tidy` clean, `go vet`, golangci-lint, `go test` on Linux
  (`-race`), macOS and Windows, and a GoReleaser snapshot build.
- Releases are cut only by pushing a `vX.Y.Z` tag; `release.yaml` runs the
  tests and GoReleaser publishes both binaries with checksums. Versions are
  injected via `-ldflags`, never hard-coded.
- Changes to the CLI surface (commands, flags, JSON fields) update
  `README.md` and `docs/usage/commands.md` in the same PR.
- Build artefacts (the `meroshare-cli` binary) are not committed.

## Governance

This constitution supersedes ad-hoc conventions. Amendments are made by PR
that updates this file, states the rationale, and bumps the version:
MAJOR for removed/redefined principles, MINOR for new principles or sections,
PATCH for clarifications. Reviewers verify compliance on every PR; any
justified deviation is recorded in the PR description.

**Version**: 1.2.1 | **Ratified**: 2026-12-02 | **Last Amended**: 2026-12-02
