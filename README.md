# meroshare-cli

A command-line client for [CDSC MeroShare](https://meroshare.cdsc.com.np), built on its web backend API
(`https://webbackend.cdsc.com.np/api/meroShare/`). Project principles live in
[`.specify/memory/constitution.md`](.specify/memory/constitution.md).

## Installation

1. Clone the repository:
```bash
git clone <repository-url>
cd meroshare-cli
```

2. Build the application:
```bash
go build -o meroshare-cli
```

3. (Optional) Install globally:
```bash
go install
```

## Usage

### MeroShare

```bash
# Find your depository participant (DP)
./meroshare-cli dp list --search nabil

# Log in (password is prompted without echo; never passed as a flag)
./meroshare-cli login --dp 13700 --username 00000000

# Non-interactive login, e.g. in scripts
MEROSHARE_PASSWORD='...' ./meroshare-cli login --client-id 174 -u 00000000

# Show your profile
./meroshare-cli whoami
./meroshare-cli whoami --json

# Log out (also deletes the local session)
./meroshare-cli logout

# Portfolio and linked banks
./meroshare-cli portfolio
./meroshare-cli bank list

# IPOs
./meroshare-cli ipo list                       # issues open to you (--all: every current issue)
./meroshare-cli ipo status                     # application history
./meroshare-cli ipo status EXAMPLE             # allotment result for one scrip
./meroshare-cli ipo apply EXAMPLE --kitta 10 --bank 2301 --json   # dry run, applies nothing
./meroshare-cli ipo apply EXAMPLE --kitta 10 --bank 2301          # preview + type scrip to confirm
./meroshare-cli ipo reapply EXAMPLE            # after a rejection (e.g. low balance)
./meroshare-cli ipo edit EXAMPLE --kitta 20    # change a pending application
./meroshare-cli ipo history                    # old (pre-migration) applications
./meroshare-cli ipo prospectus EXAMPLE         # download the prospectus PDF

# Holdings, WACC and reports
./meroshare-cli shares                         # free / pledged / locked / frozen balances
./meroshare-cli transactions --from 2026-01-01 --to 2026-06-30
./meroshare-cli wacc                           # WACC report; `wacc EXAMPLE` for one scrip
./meroshare-cli wacc pending                   # scrips whose purchase source is pending
./meroshare-cli holdings EXAMPLE               # short / long-term holding periods
./meroshare-cli pledge
./meroshare-cli dashboard
./meroshare-cli activity ; ./meroshare-cli payments

# Selling: EDIS transfer of sold shares to your broker
./meroshare-cli edis check
./meroshare-cli edis pending
./meroshare-cli edis transfer 1234567890123    # preview + type scrip to confirm

# Account
./meroshare-cli profile                        # KYC details
./meroshare-cli password change --generate     # new password saved to a 0600 file, never printed
./meroshare-cli pin change
./meroshare-cli bank requests                  # bank-change requests
```

See [docs/usage/commands.md](docs/usage/commands.md) for every command and flag.

`ipo apply` blocks money in your bank account. It checks the issue window, unit limits and
existing applications first, and asks for the CRN and transaction PIN without echo (or reads
`MEROSHARE_CRN` / `MEROSHARE_TXN_PIN`). `MEROSHARE_CRN` is one value for all banks; set it for the
bank you're applying with if your CRNs differ. The request is sent **once and never retried**:
if the result is `unknown`, don't apply again, and check `ipo status` instead. `ipo reapply` and
`ipo edit` follow the same rules and are allowed only when MeroShare itself offers that action.

Everything that changes something (apply, reapply, edit, EDIS transfer, password/PIN change, bank
change request) previews first and needs a typed confirmation, or `--yes` when not interactive.
Secrets (password, CRN, PIN) are never command-line flags.

The session token is saved to `$MEROSHARE_CONFIG_DIR/session.json` (default
`~/.config/meroshare-cli/session.json`) with mode `0600`.

| Variable | Purpose |
|---|---|
| `MEROSHARE_PASSWORD` | Password for `login` (and the old password for `password change`) |
| `MEROSHARE_NEW_PASSWORD` / `MEROSHARE_NEW_TXN_PIN` | New values for `password change` / `pin change` |
| `MEROSHARE_CRN` / `MEROSHARE_TXN_PIN` | CRN and PIN for apply / reapply / edit |
| `MEROSHARE_CONFIG_DIR` | Where the session file is stored |
| `MEROSHARE_API_URL` | Override the API base URL (testing) |

## Use it from Claude or Codex

The skill and the MCP server can be installed directly into Claude Code, Claude Desktop / claude.ai
and Codex. See **[docs/install.md](docs/install.md)** for every route.

Quickest, in Claude Code (needs `meroshare-mcp` on your `PATH`):

```
/plugin marketplace add umesh-khatiwada/meroshare-cli
/plugin install meroshare@meroshare-cli
```

| Path | What |
|---|---|
| `plugins/meroshare/` | Claude Code plugin: skill + `.mcp.json` |
| `plugins/meroshare/skills/meroshare/` | The skill (canonical copy) |
| `.claude/skills/meroshare`, `.agents/skills/meroshare` | Symlinks so Claude Code / Codex load the skill inside this repo |
| `.claude-plugin/marketplace.json` | Makes this repo a Claude Code plugin marketplace |

## MCP server (`meroshare-mcp`)

A Go [Model Context Protocol](https://modelcontextprotocol.io) server (stdio) built on the
official `github.com/modelcontextprotocol/go-sdk`. Tools:

| Tool | Description |
|---|---|
| `list_dps` | List / search depository participants |
| `login` | Log in with credentials from the server's environment |
| `whoami` | Profile of the logged-in user |
| `logout` | Log out and delete the saved session |
| `list_open_issues`, `ipo_status`, `ipo_history`, `list_banks`, `portfolio` | Read-only IPO and account data |
| `my_details`, `password_policy`, `dashboard`, `activity_log`, `payment_history` | Read-only profile and account data |
| `share_balance`, `transactions`, `pledges`, `wacc_report`, `wacc_pending`, `purchase_history`, `holding_periods`, `demat_reversals` | Read-only holdings and reports |
| `edis_pending`, `edis_report`, `edis_check`, `bank_requests` | Read-only EDIS and bank-change status |
| `preview_ipo_application` / `apply_ipo`, `preview_ipo_reapply` / `reapply_ipo`, `preview_ipo_edit` / `edit_ipo` | **Only with `MEROSHARE_MCP_ALLOW_APPLY=1`.** Preview returns a one-time token; the action asks the user to confirm (where the client supports it) and blocks money |
| `preview_edis_transfer` / `edis_transfer` | **Only with `MEROSHARE_MCP_ALLOW_EDIS=1`.** Moves sold shares to the broker, same token + confirmation flow |
| `change_password`, `change_transaction_pin` | **Only with `MEROSHARE_MCP_ALLOW_ACCOUNT_CHANGES=1`.** The values are asked from the user by the client (elicitation), never passed through the model; refused on clients without that support |

> Setting `MEROSHARE_MCP_ALLOW_APPLY=1` lets an MCP client move money from your bank account, and
> `MEROSHARE_MCP_ALLOW_EDIS=1` lets it move shares out of your demat. Leave them unset unless you
> want an AI assistant to do that on your confirmation.

The password is **never** a tool argument, so it never passes through the model. Either run
`meroshare-cli login` once in a terminal (the MCP server shares the same session file), or set
credentials in the server's env:

```bash
go build -o meroshare-mcp ./cmd/meroshare-mcp

# Claude Code
claude mcp add meroshare \
  -e MEROSHARE_DP=13700 -e MEROSHARE_USERNAME=00000000 -e MEROSHARE_PASSWORD='...' \
  -- /path/to/meroshare-mcp
```

Claude Desktop / other clients (`mcpServers` config):

```json
{
  "mcpServers": {
    "meroshare": {
      "command": "/path/to/meroshare-mcp",
      "env": {
        "MEROSHARE_DP": "13700",
        "MEROSHARE_USERNAME": "00000000",
        "MEROSHARE_PASSWORD": "..."
      }
    }
  }
}
```

`MEROSHARE_CLIENT_ID` can be used instead of `MEROSHARE_DP` to skip the DP lookup.

### Timezone Command

Display the current date in a specified timezone.

```bash
./meroshare-cli timezone [timezone]
```

#### Examples

```bash
# Get current date in UTC
./meroshare-cli timezone UTC

# Get current date in New York timezone
./meroshare-cli timezone America/New_York

# Get current date in Tokyo timezone
./meroshare-cli timezone Asia/Tokyo

# Get current date with custom format
./meroshare-cli timezone UTC --date "2006-01-02 15:04:05"
```

#### Options

- `--date`: Specify the date format (default is RFC3339 date format)

#### Common Timezones

- `UTC` - Coordinated Universal Time
- `America/New_York` - Eastern Time
- `America/Los_Angeles` - Pacific Time
- `Europe/London` - Greenwich Mean Time
- `Asia/Tokyo` - Japan Standard Time
- `Asia/Kolkata` - India Standard Time

## Development

### Running Tests

```bash
go vet ./...
go test ./...
```

Tests use `httptest` fakes only; they never call the real MeroShare backend.

### CI and releases

- `.github/workflows/ci.yaml` — on every push/PR to `main`: gofmt, `go mod tidy` check, `go vet`,
  golangci-lint, tests on Linux (with `-race`), macOS and Windows, builds both binaries, and a
  GoReleaser snapshot dry-run.
- `.github/workflows/release.yaml` — on a `v*` tag: runs tests, then GoReleaser publishes a GitHub
  Release with `meroshare-cli` and `meroshare-mcp` for linux/darwin/windows × amd64/arm64 plus
  `checksums.txt`.

```bash
git tag v0.1.0 && git push origin v0.1.0
```

### Building

```bash
go build -o meroshare-cli .
go build -o meroshare-mcp ./cmd/meroshare-mcp
```

### Contributing

1. Fork the repository
2. Create a feature branch
3. Make your changes
4. Run tests
5. Submit a pull request

## License

[Add your license information here]