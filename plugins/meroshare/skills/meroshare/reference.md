# meroshare-cli developer reference

## Code map

| Path | Role |
|---|---|
| `main.go`, `cmd/` | Cobra CLI. Wiring and output only (`root.go`, `auth.go`, `dp.go`, `ipo.go`, `account.go`) |
| `cmd/meroshare-mcp/main.go` | MCP server binary (stdio). Stdout is reserved for JSON-RPC; logs go to stderr |
| `internal/meroshare/` | HTTP client: one method per endpoint, typed structs, `APIError`, `ErrUnauthorized` |
| `internal/ipo/` | Shared IPO workflow: `Prepare` (resolve and validate, no side effects) and `Submit` (exactly one POST, never retried); `reapply.go`: `PrepareReapply`, `PrepareEdit`, `SubmitChange` |
| `internal/account/` | Password / PIN change workflow: policy validation, generator, pending 0600 file written before the call, redaction |
| `internal/edis/` | EDIS workflow: `Check`, `Prepare`, `Submit` (one transfer POST per settlement, never retried); `edisfake/` test backend |
| `internal/session/` | Token persistence (`session.json`, 0600, atomic write) |
| `internal/mcpserver/` | MCP tools: `ipo.go`/`ipo_extra.go` (apply/reapply/edit, gate `MEROSHARE_MCP_ALLOW_APPLY`), `edis.go` (gate `MEROSHARE_MCP_ALLOW_EDIS`), `account.go` (gate `MEROSHARE_MCP_ALLOW_ACCOUNT_CHANGES`, secrets via elicitation), `reports.go` (read-only) |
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
| GET | `applicantForm/reapply/{companyShareId}` | yes | `ReapplyForm` | form for reapply/edit (demat, boid, accountNumber, customerId, branch, type, bankId, appliedKitta) |
| POST | `applicantForm/share/reapply/{applicantFormId}` | yes | reapply | **Moves money.** Apply body. HTTP 201 = accepted (live-verified 2026-12-04) |
| POST | `applicantForm/share/edit/{applicantFormId}` | yes | edit | **Moves money.** Apply body + `id`. Not yet verified live |
| POST | `companyShare/currentIssue` | yes | all current issues | `ipo list --all` |
| POST / GET | `migrated/applicantForm/search/`, `migrated/applicantForm/report/{id}` | yes | old history | `ipo history` |
| GET | `applicantForm/report/pdf/{id}`, `prospectus/{companyShareId}` | yes | PDFs | `doBytes` |
| POST | `changePassword/` | yes | `ChangePassword` | `{oldPassword,newPassword,confirmPassword}`; **HTTP 202** = success (live-verified) |
| POST | `changeTransactionPIN/` | yes | `ChangeTransactionPIN` | `{oldTransactionPIN,newTransactionPIN,confirmTransactionPIN}` |
| GET | `../passwordPolicy/used/` | yes | `PasswordPolicy` | live: length 4-15, ≥3 lowercase |
| GET | `../meroShareView/myDetail/{demat}` | yes | `MyDetail` | KYC detail |
| POST | `../meroShareView/myTransaction/` | yes | transactions | `{boid, clientCode, script, requestTypeScript, fromDate, toDate, page, size}` |
| POST | `../meroShareView/myShare/` | yes | share balances | `{sortBy:"CCY_SHORT_NAME", demat:[d], clientCode, page, size, sortAsc}` |
| POST | `../meroShareView/myPledgor/`, `myPledgee/` | yes | pledges | `{boid, page, size, sortAsc}` |
| POST | `../meroShareView/report/{myTransaction,myShare,myPledgor,myPledgee,myPortfolio,dematReversal}/{csv,pdf}` | yes | exports | same body as the list |
| POST | `../myPurchase/{share,search/wacc,view,purchaseHistory,waccReport,waccSummaryReport}/` | yes | WACC | `{demat[, scrip]}`; `share/` `{isFilterByAllScript}` |
| GET / POST | `../myHoldings/wacc/`, `../myHoldings/`, `../myHoldings/summary/` | yes | holding periods | `{demat, isin}` |
| POST | `activityLog/search/`, `dematReversal/`, `../payment/paymentHistory/search/` | yes | logs | `filterFieldParams` / `filterDateParams` search bodies |
| GET | `../dashboard/companyShare/{closing,active}/`, `../dashboard/{broadcast,expiry}/message/` | yes | dashboard | |
| POST / GET | `../EDIS/transfer/active/` `{demat}`, `../EDIS/transfer/detail/{settleId}` | yes | EDIS pending | |
| POST | `../EDIS/transfer/check/` then `../EDIS/transfer/` | yes | EDIS transfer | **Moves shares.** Array of contracts (+`isEdit:true`); no PIN. Not yet verified live |
| GET | `../EDIS/check/`, `../EDIS/accountType/check/` | yes | EDIS availability | non-2xx = blocked (WACC pending) |
| POST | `../EDIS/report/search/`, `../EDIS/nodel/` | yes | EDIS reports | |
| GET / POST | `../bankRequest/`, `bank/`, `branch/{code}`, `accountType/` | yes | bank change | POST body `{accountNumber, accountType, bankCode, bankName, branchId, branchCode, branchName}`; not yet verified live |

Not implemented (writes the web app has): `../myPurchase/upload/` (update purchase source / WACC
rows: array of edited rows with `isEdit, userPrice, remarks`), `../myHoldings/save/` (override holding
days / ST-LT), `../payment/` (renewal payment through a payment partner, needs a browser),
`auth/forgetPassword/` (needs the user's own details / OTP).

Endpoint paths were extracted from the MeroShare web app's JS bundle (`main.*.bundle.js`); the
web app's `API_ENDPOINT` is `https://webbackend.cdsc.com.np/api/`.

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
