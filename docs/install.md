# Installing the MeroShare skill and MCP server

This repo ships two things an AI agent can use:

- **The `meroshare` skill** (`plugins/meroshare/skills/meroshare/`). It teaches the agent the
  commands, the IPO apply workflow and the safety rules.
- **The `meroshare-mcp` server.** It gives the agent tools for open IPOs, status, portfolio, banks
  and, only if you allow it, IPO apply.

| Client | Skill | MCP server |
|---|---|---|
| Claude Code | Plugin (both in one step) or `~/.claude/skills` | Plugin or `claude mcp add` |
| Claude Desktop / claude.ai | Upload a ZIP | `claude_desktop_config.json` |
| Codex (CLI / IDE) | `~/.agents/skills` | `codex mcp add` or `~/.codex/config.toml` |

> **Pick one route per client.** If you install the Claude Code plugin *and* also symlink the skill
> into `~/.claude/skills`, you'll get two copies (`meroshare` and `meroshare:meroshare`). Inside
> this repo, `.claude/skills/meroshare` also loads automatically.

---

## 1. Get the binaries

**From a release** (once a `v*` tag is published): download the archive for your OS from
<https://github.com/umesh-khatiwada/meroshare-cli/releases>. It contains `meroshare-cli` and
`meroshare-mcp`. Put both on your `PATH`.

**From source** (Go 1.25+):

```bash
git clone https://github.com/umesh-khatiwada/meroshare-cli && cd meroshare-cli
go build -o "$(go env GOPATH)/bin/meroshare-cli" .
go build -o "$(go env GOPATH)/bin/meroshare-mcp" ./cmd/meroshare-mcp
# make sure $(go env GOPATH)/bin is on your PATH
meroshare-cli --version && meroshare-mcp --version
```

`go install github.com/...` doesn't work because the module path is `meroshare-cli`, so build
from the clone instead.

**Log in once.** The MCP server reuses the CLI's session:

```bash
meroshare-cli dp list --search <your DP>
meroshare-cli login --dp <DP code> -u <username>     # password prompted, never a flag
```

---

## 2. Claude Code

### Option A: plugin (skill + MCP server together)

In Claude Code:

```
/plugin marketplace add umesh-khatiwada/meroshare-cli
/plugin install meroshare@meroshare-cli
```

Claude Code 2.1.275 or later can do it in one step:
`/plugin install meroshare --marketplace umesh-khatiwada/meroshare-cli`.

- The plugin's MCP server runs `meroshare-mcp` from your `PATH` (see step 1).
- It installs from the default branch, so it works once the plugin files are merged to `main`. To
  try it before then, use a local clone: `/plugin marketplace add /path/to/meroshare-cli`, or
  start Claude with `claude --plugin-dir ./plugins/meroshare`.
- Check it with `/mcp` (the `meroshare` server should be connected) and `/plugin`.

### Option B: manual

```bash
# Skill, available in every project (or copy the folder instead of symlinking)
ln -s /path/to/meroshare-cli/plugins/meroshare/skills/meroshare ~/.claude/skills/meroshare

# MCP server for your user (all projects); read-only unless you opt in to apply
claude mcp add --scope user meroshare -- "$(command -v meroshare-mcp)"
```

---

## 3. Claude Desktop and claude.ai

### MCP server (Claude Desktop only)

Open **Settings → Developer → Edit Config**, or edit the file directly:

| OS | File |
|---|---|
| macOS | `~/Library/Application Support/Claude/claude_desktop_config.json` |
| Windows | `%APPDATA%\Claude\claude_desktop_config.json` |
| Linux | `~/.config/Claude/claude_desktop_config.json` |

```json
{
  "mcpServers": {
    "meroshare": {
      "command": "/absolute/path/to/meroshare-mcp",
      "args": []
    }
  }
}
```

Use an **absolute path**: apps started from the desktop often don't see your shell's `PATH`. Quit
Claude Desktop fully and reopen it. If the server doesn't show up, check the logs: macOS
`~/Library/Logs/Claude/mcp*.log`, Windows `%APPDATA%\Claude\logs`.

### Skill (Claude Desktop and claude.ai)

1. Turn on **Settings → Capabilities → Code execution and file creation**. On Team and Enterprise
   plans, an owner enables skills for the organization.
2. Build the ZIP. Its top level must be the `meroshare/` folder containing `SKILL.md`:
   ```bash
   cd plugins/meroshare/skills && zip -r meroshare-skill.zip meroshare
   ```
3. Go to **Customize → Skills → + → Upload a skill**, choose `meroshare-skill.zip` and switch it on.

---

## 4. Codex (CLI and IDE extension)

### Skill

Codex reads user skills from `~/.agents/skills/` and repo skills from `.agents/skills/`. This repo
already has `.agents/skills/meroshare`, so Codex picks it up when you work here. For every project:

```bash
mkdir -p ~/.agents/skills
ln -s /path/to/meroshare-cli/plugins/meroshare/skills/meroshare ~/.agents/skills/meroshare
```

Restart Codex if the skill doesn't appear in the skills list.

### MCP server

```bash
codex mcp add meroshare -- "$(command -v meroshare-mcp)"
codex mcp list
```

Or in `~/.codex/config.toml`:

```toml
[mcp_servers.meroshare]
command = "/absolute/path/to/meroshare-mcp"
args = []
# Pass variables through from your shell by name, so values aren't written into this file:
env_vars = ["MEROSHARE_MCP_ALLOW_APPLY", "MEROSHARE_CRN", "MEROSHARE_TXN_PIN"]
tool_timeout_sec = 60
```

Codex's docs don't say whether it supports MCP elicitation. Without it, `apply_ipo` relies on
Codex's own tool-approval prompt plus the one-time preview token.

---

## 5. Allowing IPO apply (optional, moves real money)

By default every route above is **read-only**: the `preview_ipo_application` and `apply_ipo`
tools aren't registered. To enable them, set these where the MCP server will see them:

| Variable | Purpose |
|---|---|
| `MEROSHARE_MCP_ALLOW_APPLY=1` | Registers the apply tools |
| `MEROSHARE_CRN` | Your bank CRN (one value for all banks) |
| `MEROSHARE_TXN_PIN` | MeroShare transaction PIN |

> **Warning**
> - `MEROSHARE_MCP_ALLOW_APPLY=1` lets an AI client block money in your bank account. The agent
>   must still show you a preview and get your confirmation, and clients that support it show you
>   a form where you type the scrip.
> - The plugin sets the apply gate to `0` **only when it isn't already set**. If you export
>   `MEROSHARE_MCP_ALLOW_APPLY=1` in your shell, the plugin's server picks it up and apply is on.
>   The same goes for any route that passes your environment through, such as Codex `env_vars`.
> - Putting the CRN or PIN as literal values in `claude_desktop_config.json`, an `env` table in
>   `config.toml`, or `claude mcp add -e ...` stores them **in plain text**. Prefer Codex's
>   `env_vars` pass-through or shell exports, or leave apply off and apply from a terminal with
>   `meroshare-cli ipo apply`, which prompts for them without echo.

---

## 6. Check it works

Ask the agent: *"Are any IPOs open on MeroShare?"* It should call `list_open_issues`, or
run `meroshare-cli ipo list`, and answer. If you get "not logged in", run `meroshare-cli login`.

## Windows notes

`.claude/skills/meroshare` and `.agents/skills/meroshare` are symlinks. On Windows checkouts with
`core.symlinks=false` they become small text files. Copy the folder instead:

```powershell
Copy-Item -Recurse plugins\meroshare\skills\meroshare $env:USERPROFILE\.claude\skills\meroshare
Copy-Item -Recurse plugins\meroshare\skills\meroshare $env:USERPROFILE\.agents\skills\meroshare
```
