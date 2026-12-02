# meroshare-cli developer reference

## Code map

| Path | Role |
|---|---|
| `main.go`, `cmd/` | Cobra CLI. Wiring and output only (`root.go`, `auth.go`, `dp.go`, `ipo.go`, `account.go`) |
| `cmd/meroshare-mcp/main.go` | MCP server binary (stdio). Stdout is reserved for JSON-RPC; logs go to stderr |
| `internal/meroshare/` | HTTP client: one method per endpoint, typed structs, `APIError`, `ErrUnauthorized` |
| `internal/ipo/` | Shared IPO workflow: `Prepare` (resolve and validate, no side effects) and `Submit` (exactly one POST, never retried) |
| `internal/session/` | Token persistence (`session.json`, 0600, atomic write) |
| `internal/mcpserver/` | MCP tools; `ipo.go` holds the gated apply tools and the confirmation-token store |
| `internal/fakeapi/` | In-process fake backend used by tests (fictional data only) |
| `plugins/meroshare/` | Claude Code plugin: `.claude-plugin/plugin.json`, `.mcp.json`, `skills/meroshare/` (canonical skill) |
| `.claude-plugin/marketplace.json` | Repo-as-marketplace for `/plugin marketplace add umesh-khatiwada/meroshare-cli` |
| `.claude/skills/meroshare`, `.agents/skills/meroshare` | Symlinks to the canonical skill (Claude Code / Codex repo scope) |
| `docs/install.md` | Install guide for Claude Code, Claude Desktop / claude.ai and Codex |
| `.specify/memory/constitution.md` | Project rules: quality, testing, UX, performance, security |
| `.github/workflows/ci.yaml`, `release.yaml`, `.goreleaser.yaml` | CI checks; tag `v*` publishes both binaries |

## Endpoints (base `https://webbackend.cdsc.com.np/api/meroShare/`)

All requests send `Origin`/`Referer: https://meroshare.cdsc.com.np`. Authenticated calls send
`Authorization: <token>`; unauthenticated ones send `Authorization: null`.

| Method | Path | Auth | Client method | Notes |
|---|---|---|---|---|
| GET | `capital/` | no | `Capitals` | `[{id, code, name}]` |
| POST | `auth/` | no | `Login` | body `{clientId, username, password}`; token in **response header** `Authorization` |
| GET | `ownDetail/` | yes | `OwnDetail` | demat, boid, clientCode, expiry dates |
| GET | `auth/logout/` | yes | `Logout` | |
| POST | `companyShare/applicableIssue/` | yes | `OpenIssues` | filter body; `{object:[...], totalCount}` |
| GET | `active/{companyShareId}` | yes | `IssueDetail` | minUnit, maxUnit, multipleOf, sharePerUnit, min/max issue dates (RFC 3339) |
| GET | `bank/` | yes | `Banks` | linked banks |
| GET | `bank/{bankId}` | yes | `BankAccounts` | `id` is the `customerId` for apply |
| POST | `applicantForm/active/search/` | yes | `Applications` | history |
| GET | `applicantForm/report/detail/{applicantFormId}` | yes | `ApplicationDetail` | allotment |
| POST | `../meroShareView/myPortfolio/` | yes | `Portfolio` | body `{sortBy, demat:[...], clientCode, page, size, sortAsc}` |
| POST | `applicantForm/share/apply` | yes | `Apply` | **Moves money.** Body below. Verified against fakes only |

Apply body. `appliedKitta`, `companyShareId` and `bankId` are **strings**; the ids are numbers:

```json
{"demat":"1301000000000000","boid":"00000000","accountNumber":"00100000001234",
 "customerId":900,"accountBranchId":5,"accountTypeId":1,"appliedKitta":"10",
 "crnNumber":"<CRN>","transactionPIN":"<PIN>","companyShareId":"803","bankId":"44"}
```

The values above are fictional. Pinned by `TestSubmitSuccessGoldenBody`.

## Adding a feature

1. Add a typed method in `internal/meroshare` with success and failure tests (httptest or `fakeapi`).
2. Put multi-step logic shared by the CLI and MCP in an `internal/` package, as with `internal/ipo`.
3. Add the CLI command in `cmd/`: `Short`, `Example`, `--json`; data to stdout, messages to stderr.
4. Add the MCP tool in `internal/mcpserver`, with annotations (`ReadOnlyHint` / `DestructiveHint`).
   Secrets are never tool arguments, and money-moving tools are gated behind an env opt-in plus a
   server-issued confirmation.
5. Update `README.md`, `docs/usage/commands.md`, `docs/install.md` (if install changes) and this skill (`plugins/meroshare/skills/meroshare/`); bump `version` in `plugins/meroshare/.claude-plugin/plugin.json`. Run `gofmt`, `go vet`,
   `golangci-lint run` and `go test -race ./...`.
6. Never commit real credentials, BOIDs, account numbers or tokens; use `fakeapi` values.
