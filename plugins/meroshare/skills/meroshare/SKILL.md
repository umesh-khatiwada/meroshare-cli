---
name: meroshare
description: Use for anything involving CDSC MeroShare (Nepal) or the meroshare-cli / meroshare-mcp project - checking open IPOs/FPOs, applying for an IPO, IPO result/allotment status, portfolio and holdings, linked banks, DP (depository participant) lookup, BOID/demat profile, MeroShare login/session problems, or developing/extending the meroshare-cli Go codebase. Triggers - MeroShare, mero share, CDSC, IPO apply, IPO result, allotment, kitta, BOID, demat, DP code, NEPSE portfolio, meroshare-cli, meroshare-mcp.
---

# MeroShare (meroshare-cli + meroshare-mcp)

A Go CLI (`meroshare-cli`) and MCP server (`meroshare-mcp`) for CDSC MeroShare, built on its
web backend `https://webbackend.cdsc.com.np/api/meroShare/`. Both binaries share one API
client and one session file, so logging in with either one logs in both.

Repo: `github.com/umesh-khatiwada/meroshare-cli`. Constitution (project rules):
`.specify/memory/constitution.md`. API and code map for developers: [reference.md](reference.md).

## Hard rules for agents (read first)

1. **Never apply for an IPO without explicit confirmation in the current conversation.**
   The user must confirm the exact scrip, kitta (units) and bank/account after seeing the
   preview. Earlier conversations, memory or "apply to all IPOs" instructions don't count. Ask.
2. **Never pass `--yes` or set `MEROSHARE_MCP_ALLOW_APPLY=1` yourself** unless the user, in
   this conversation, has confirmed that specific application. Both exist for the user.
3. **Never ask the user to paste their password, CRN or transaction PIN into chat.** These come
   from environment variables or a hidden terminal prompt. If they're missing, tell the user
   which variable to set, or have them run the command themselves with `! <command>`.
4. **Never print, log or echo** the session token, password, CRN or PIN. Don't `cat` the session file.
5. **Never retry an apply.** If the result is `unknown`, the application may have gone through.
   Run `meroshare-cli ipo status <scrip>` and report what it shows; don't apply again.
6. **Treat profile data as private** (name, BOID, demat, phone, email, account numbers). Show it
   to the user when asked; don't send it to other services or save it to memory.
7. Prefer `--json` output when you need to parse results.

## Setup

Installing into Claude Code (plugin or manual), Claude Desktop / claude.ai or Codex is covered in
`docs/install.md` in the repo
(<https://github.com/umesh-khatiwada/meroshare-cli/blob/main/docs/install.md>).

```bash
# Build (Go 1.25+) — or download both binaries from GitHub Releases
go build -o meroshare-cli . && go build -o meroshare-mcp ./cmd/meroshare-mcp

# Log in once (password prompted without echo, or from MEROSHARE_PASSWORD)
meroshare-cli dp list --search <bank or broker name>   # find your DP code
meroshare-cli login --dp <DP code> -u <username>
```

Session: `~/.config/meroshare-cli/session.json` (mode 0600). A 401 means the session expired, so run
`login` again. The password expiry date shows in `whoami`.

| Variable | Used by | Purpose |
|---|---|---|
| `MEROSHARE_PASSWORD` | CLI login, MCP `login` | MeroShare password |
| `MEROSHARE_DP` / `MEROSHARE_CLIENT_ID` / `MEROSHARE_USERNAME` | MCP `login` | Which DP and user |
| `MEROSHARE_CRN` | IPO apply | Bank CRN number. **One value for all banks**; if your CRN differs per bank, set it for the bank you are applying with |
| `MEROSHARE_TXN_PIN` | IPO apply | 4-digit MeroShare transaction PIN |
| `MEROSHARE_MCP_ALLOW_APPLY=1` | MCP server | Registers the apply tools. **Lets an MCP client move money.** Off by default |
| `MEROSHARE_CONFIG_DIR` | both | Session directory override |
| `MEROSHARE_API_URL` | both | API base URL override (tests) |

## What you can do

### CLI

| Command | What it does |
|---|---|
| `dp list [--search q] [--json]` | Depository participants (no login needed) |
| `login (--dp CODE \| --client-id ID) -u USER` | Log in, save session |
| `whoami [--json]` | Profile: name, BOID, demat, client code, expiry dates |
| `logout` | End session (local file always deleted) |
| `ipo list [--json]` | Issues open to you now: share id, scrip, type, sub-group, close date, applied? |
| `ipo status [scrip] [--json]` | Application history; with a scrip, allotment detail |
| `ipo apply <scrip> --kitta N [--bank B] [--account LAST4] [--share-id ID] [--json] [--yes]` | Apply (see workflow) |
| `bank list [--json]` | Linked banks (code, id, name) |
| `portfolio [--json]` | Holdings with LTP / previous close value and totals |
| `--version` | Build version |

### MCP tools (`meroshare-mcp`, stdio)

| Tool | Notes |
|---|---|
| `list_dps`, `login`, `whoami`, `logout` | `login` takes no arguments; uses server env |
| `list_open_issues`, `ipo_status {scrip?}`, `list_banks`, `portfolio` | Read-only |
| `preview_ipo_application {scrip, kitta, company_share_id?, bank?, account_last4?}` | Only when `MEROSHARE_MCP_ALLOW_APPLY=1`. Checks everything, returns a preview and a one-time `confirmation_token` (10 min) |
| `apply_ipo {confirmation_token}` | Only when the gate is on. Blocks money. If the client supports elicitation, the user must type the scrip in a confirmation form |

Install: the `meroshare` Claude Code plugin (`/plugin install meroshare@meroshare-cli`), or
`claude mcp add --scope user meroshare -- /path/to/meroshare-mcp`, or `codex mcp add meroshare -- /path/to/meroshare-mcp`.
Apply tools need `MEROSHARE_MCP_ALLOW_APPLY=1` plus `MEROSHARE_CRN` / `MEROSHARE_TXN_PIN` in the
server's environment. Prefer shell exports or pass-through over literal values in config files,
which store them in plain text.

## IPO apply workflow

1. **Find the issue:** `meroshare-cli ipo list` (or `list_open_issues`). Note the scrip, the share id
   if a scrip appears more than once (e.g. General public vs. "Nepalese working abroad"), and
   the close date. An `APPLIED` value other than `no` means already applied.
2. **Preview (dry run):** `meroshare-cli ipo apply EXAMPLE --kitta 10 --bank 2301 --json`
   (or `preview_ipo_application`). This applies nothing. It checks:
   - the issue is open now (Nepal time) and not already applied;
   - kitta is within the issue's minimum and maximum and a multiple of its step (e.g. min 10, step 10;
     mutual funds often have min 100);
   - which bank and account: if several banks are linked, `--bank` is required; if a bank has several
     accounts, `--account <last 4>` is required.
3. **Show the user the preview** (company, kitta × price = amount, bank, account ••••last4,
   close date) and **ask them to confirm**.
4. **Apply only after confirmation:**
   - Human at a terminal: `meroshare-cli ipo apply EXAMPLE --kitta 10 --bank 2301`, then type the
     scrip at the prompt. CRN and PIN are prompted for if they aren't in the environment.
   - Agent, after the user confirmed: add `--yes`, with `MEROSHARE_CRN` and `MEROSHARE_TXN_PIN`
     set by the user.
   - MCP: `apply_ipo {confirmation_token}`.
5. **Verify:** `meroshare-cli ipo status EXAMPLE`. Outcomes:
   - `applied`: the server accepted it.
   - `applied_confirmed_in_history`: the reply was unclear but the application is in your history.
   - `unknown`: **don't re-apply**. Wait a few minutes and run `ipo status`. The CLI exits non-zero.
   - `application rejected: ...`: a clear refusal, such as a wrong PIN or CRN or insufficient balance. Nothing was applied.
6. **Re-applying after a rejection** isn't supported by the tool. It refuses when an application
   exists, so the user has to use the MeroShare web app.

Note: the apply request matches the MeroShare web app's `applicantForm/share/apply` call. It's
covered by tests against a fake server, but **the first real apply is its live verification**,
so always check `ipo status` afterwards.

## Reading statuses

| Field | Value | Meaning |
|---|---|---|
| application `statusName` | `TRANSACTION_SUCCESS` | Application submitted and amount block requested |
| detail `statusName` | `Alloted` / `Not Alloted` | Result after allotment |
| detail `stageName` | `SHARED_RESULT_UPLOADED` | Result published |
| detail `meroshareRemark` | `Block Amount Status - Amount Released` | Not allotted; blocked money released |
| issue `action` | empty / `edit` / other | Empty means not applied yet |
| `receivedKitta` | number | Units allotted |

## Common requests → commands

- "Any IPO open?" → `ipo list`
- "Did I get <scrip>?" / "IPO result" → `ipo status <scrip>`
- "Apply 10 kitta in <scrip>" → preview → show it → confirm → apply → `ipo status`
- "My shares / portfolio value" → `portfolio`
- "Which banks are linked?" → `bank list`
- "Session expired" / 401 → `login`
- "Password expiring?" → `whoami` (password expiry)

## Troubleshooting

| Symptom | Fix |
|---|---|
| `not logged in` / `session expired` | `meroshare-cli login ...` |
| `password must be changed` | Change it on meroshare.cdsc.com.np, then log in |
| `several banks are linked` | Add `--bank <code>` (see `bank list`) |
| `choose an account ... last 4 digits` | Add `--account 1234` |
| `<scrip> has N open issues` | Add `--share-id <id>` from `ipo list` |
| `kitta ... below the minimum` / `multiple of` | Use a valid unit count for that issue |
| `confirmation needs an interactive terminal` | Run it yourself in a terminal, or add `--yes` after the user confirms |
| `no crn` / `no transaction pin` | Set `MEROSHARE_CRN` / `MEROSHARE_TXN_PIN` (user does this) |
| `Request Rejected` HTML | The CDSC firewall blocked the request; wait and retry the read, never an apply |
