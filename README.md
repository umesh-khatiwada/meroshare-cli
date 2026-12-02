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
./meroshare-cli ipo list                       # issues open to you
./meroshare-cli ipo status                     # application history
./meroshare-cli ipo status EXAMPLE             # allotment result for one scrip
./meroshare-cli ipo apply EXAMPLE --kitta 10 --bank 2301 --json   # dry run, applies nothing
./meroshare-cli ipo apply EXAMPLE --kitta 10 --bank 2301          # preview + type scrip to confirm
```

`ipo apply` blocks money in your bank account. It checks the issue window, unit limits and
existing applications first, and asks for the CRN and transaction PIN without echo (or reads
`MEROSHARE_CRN` / `MEROSHARE_TXN_PIN`). `MEROSHARE_CRN` is one value for all banks; set it for the
bank you're applying with if your CRNs differ. The request is sent **once and never retried**:
if the result is `unknown`, don't apply again, and check `ipo status` instead. Re-applying after a
rejection isn't supported; use the MeroShare web app.

The session token is saved to `$MEROSHARE_CONFIG_DIR/session.json` (default
`~/.config/meroshare-cli/session.json`) with mode `0600`.

| Variable | Purpose |
|---|---|
| `MEROSHARE_PASSWORD` | Password for `login` |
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
| `list_open_issues`, `ipo_status`, `list_banks`, `portfolio` | Read-only IPO and account data |
| `preview_ipo_application`, `apply_ipo` | **Only with `MEROSHARE_MCP_ALLOW_APPLY=1`.** Preview returns a one-time token; apply asks the user to confirm (where the client supports it) and blocks money |

> Setting `MEROSHARE_MCP_ALLOW_APPLY=1` lets an MCP client move money from your bank account.
> Leave it unset unless you want an AI assistant to apply for IPOs on your confirmation.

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