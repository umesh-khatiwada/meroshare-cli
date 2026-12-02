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
```

The session token is saved to `$MEROSHARE_CONFIG_DIR/session.json` (default
`~/.config/meroshare-cli/session.json`) with mode `0600`.

| Variable | Purpose |
|---|---|
| `MEROSHARE_PASSWORD` | Password for `login` |
| `MEROSHARE_CONFIG_DIR` | Where the session file is stored |
| `MEROSHARE_API_URL` | Override the API base URL (testing) |

## MCP server (`meroshare-mcp`)

A Go [Model Context Protocol](https://modelcontextprotocol.io) server (stdio) built on the
official `github.com/modelcontextprotocol/go-sdk`. Tools:

| Tool | Description |
|---|---|
| `list_dps` | List / search depository participants |
| `login` | Log in with credentials from the server's environment |
| `whoami` | Profile of the logged-in user |
| `logout` | Log out and delete the saved session |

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