---
name: meroshare
description: Use for anything involving CDSC MeroShare (Nepal) or the meroshare-cli / meroshare-mcp project - open IPOs/FPOs, applying / re-applying / editing an IPO application, IPO result/allotment, portfolio, share balances, transaction history, WACC / purchase source, holding periods, pledges, EDIS transfer of sold shares, password or transaction PIN change, bank change requests, KYC profile, linked banks, DP lookup, login/session problems, or developing meroshare-cli. Triggers - MeroShare, mero share, CDSC, IPO apply, reapply, IPO result, allotment, kitta, BOID, demat, DP code, NEPSE portfolio, WACC, EDIS, change password, transaction PIN, meroshare-cli, meroshare-mcp.
---

# MeroShare (meroshare-cli + meroshare-mcp)

A Go CLI (`meroshare-cli`) and MCP server (`meroshare-mcp`) for CDSC MeroShare, built on its
web backend `https://webbackend.cdsc.com.np/api/`. Both binaries share one API client and one
session file, so logging in with either one logs in both. They cover what the MeroShare web app
does: IPOs (apply, reapply, edit, results, prospectus), holdings and reports, WACC, EDIS, password /
PIN change and bank change requests.

Repo: `github.com/umesh-khatiwada/meroshare-cli`. Constitution (project rules):
`.specify/memory/constitution.md`. API and code map for developers: [reference.md](reference.md).

## Hard rules for agents (read first)

1. **Never do a changing action without explicit confirmation in the current conversation.**
   Changing actions: `ipo apply`, `ipo reapply`, `ipo edit` (move money), `edis transfer` (moves
   shares out of the demat), `password change`, `pin change`, `bank request-change`. Show the
   preview, then the user must confirm the exact details (scrip, kitta, bank/account; settlements;
   which account). Earlier conversations, memory or "do it for all" instructions don't count. Ask.
2. **Never pass `--yes` or set any `MEROSHARE_MCP_ALLOW_*` gate yourself** unless the user, in this
   conversation, has confirmed that specific action. They exist for the user.
3. **Never ask the user to paste a password, CRN or transaction PIN into chat.** They come from
   environment variables, a hidden terminal prompt, or (MCP) a client form the model never sees.
   If missing, tell the user which variable to set, or have them run the command with `! <command>`.
4. **Never print, log or echo** the session token, password, CRN, PIN, or the contents of a
   pending-password file. Don't `cat` the session file.
5. **Never retry a changing action.** If the result is `unknown`, it may have gone through: check
   (`ipo status <scrip>`, `edis report`, `whoami` password expiry) and report; don't send it again.
6. **Treat profile data as private** (name, BOID, demat, phone, email, address, account numbers).
   Show it to the user when asked; don't send it to other services or save it to memory.
7. Prefer `--json` output when you need to parse results.

## Setup

Installing into Claude Code (plugin or manual), Claude Desktop / claude.ai or Codex is covered in
`docs/install.md` in the repo.

```bash
go build -o meroshare-cli . && go build -o meroshare-mcp ./cmd/meroshare-mcp
meroshare-cli dp list --search <bank or broker name>   # find your DP code
meroshare-cli login --dp <DP code> -u <username>
```

Session: `~/.config/meroshare-cli/session.json` (mode 0600). **Sessions expire within minutes to an
hour.** A 401, `session expired`, or an HTTP 500 "Something went wrong" from a read (e.g. `ipo status`)
usually means an expired session, not an outage: log in once, then retry the read.

| Variable | Used by | Purpose |
|---|---|---|
| `MEROSHARE_PASSWORD` | login, MCP `login`, `password change` (old) | MeroShare password |
| `MEROSHARE_DP` / `MEROSHARE_CLIENT_ID` / `MEROSHARE_USERNAME` | MCP `login` | Which DP and user |
| `MEROSHARE_CRN` | apply / reapply / edit | Bank CRN. **A CRN belongs to one bank**: apply through the bank it was issued for |
| `MEROSHARE_TXN_PIN` | apply / reapply / edit, `pin change` (old) | 4-digit transaction PIN |
| `MEROSHARE_NEW_PASSWORD` / `MEROSHARE_NEW_TXN_PIN` | `password change` / `pin change` | New values (else hidden prompt / `--generate`) |
| `MEROSHARE_MCP_ALLOW_APPLY=1` | MCP | Registers apply / reapply / edit tools (**moves money**) |
| `MEROSHARE_MCP_ALLOW_EDIS=1` | MCP | Registers EDIS transfer tools (**moves shares**) |
| `MEROSHARE_MCP_ALLOW_ACCOUNT_CHANGES=1` | MCP | Registers password / PIN change tools |
| `MEROSHARE_CONFIG_DIR` / `MEROSHARE_API_URL` | both | Session dir / API base override |

## What you can do

Full flags: `docs/usage/commands.md`. ⚠ = changing action (preview → confirm → once).

| Area | CLI | MCP tool |
|---|---|---|
| Session | `dp list`, `login`, `whoami`, `logout` | `list_dps`, `login`, `whoami`, `logout` |
| Profile | `profile` (KYC, account masked), `dashboard`, `activity`, `payments` | `my_details`, `dashboard`, `activity_log`, `payment_history` |
| IPO read | `ipo list [--all]`, `ipo status [scrip]`, `ipo history` (old), `ipo report-pdf`, `ipo prospectus` | `list_open_issues`, `ipo_status`, `ipo_history` |
| IPO ⚠ | `ipo apply`, `ipo reapply`, `ipo edit` | `preview_ipo_application`/`apply_ipo`, `preview_ipo_reapply`/`reapply_ipo`, `preview_ipo_edit`/`edit_ipo` |
| Holdings | `portfolio`, `shares`, `transactions`, `pledge`, `holdings`, `demat-reversal` | `portfolio`, `share_balance`, `transactions`, `pledges`, `holding_periods`, `demat_reversals` |
| WACC | `wacc [scrip] [--statement]`, `wacc pending`, `purchase history <scrip>` | `wacc_report`, `wacc_pending`, `purchase_history` |
| EDIS | `edis check`, `edis pending`, `edis show`, `edis report`, `edis nodel`; ⚠ `edis transfer` | `edis_check`, `edis_pending`, `edis_report`; ⚠ `preview_edis_transfer`/`edis_transfer` |
| Security ⚠ | `password policy`, `password change`, `pin change` | `password_policy`; ⚠ `change_password`, `change_transaction_pin` |
| Banks | `bank list`, `bank requests`, `bank banks`, `bank branches`, `bank account-types`; ⚠ `bank request-change` | `list_banks`, `bank_requests` |

Reports support `--csv FILE` / `--pdf FILE` (files 0600, never overwritten without `--force`).

## IPO apply workflow

1. **Find the issue:** `ipo list`. Note scrip, share id if a scrip appears twice (general public vs.
   "Nepalese working abroad"), close date.
2. **Preview:** `ipo apply EXAMPLE --kitta 10 --bank 2301 --json` (applies nothing). Checks the issue is
   open (Nepal time) and not applied, kitta min/max/step, bank and account (`--bank` needed with
   several banks, `--account <last4>` with several accounts).
3. **Show the preview** (company, kitta × price = amount, bank, account ••••last4, close date). **Ask.**
   With several banks, ask which bank the CRN belongs to; never infer it.
4. **Apply after confirmation:** human at a terminal types the scrip; an agent adds `--yes` with
   `MEROSHARE_CRN` / `MEROSHARE_TXN_PIN` set by the user; MCP: `apply_ipo {confirmation_token}`.
5. **Verify** with `ipo status EXAMPLE`: `applied`, `applied_confirmed_in_history`, `unknown`
   (**don't re-apply**, wait and check status), or `application rejected: ...` (nothing applied).

**Reapply** (`ipo reapply <scrip>`): only when MeroShare offers it, i.e. the application was rejected
(e.g. `Rejected` + `Low Balance`). Ask the user to confirm the account was topped up. Same preview →
confirm → one request → `ipo status`. **Edit** (`ipo edit <scrip> --kitta N`): only for a pending
application where MeroShare offers "edit"; the bank can't be changed there.

## EDIS workflow (after selling)

1. `edis check`: if WACC / purchase source is pending, EDIS is blocked; see `wacc pending` and tell the
   user to update the purchase source on the website.
2. `edis pending` → `edis show <settlement-id>` for detail.
3. `edis transfer <id>... --json` (dry run), show scrip / quantity / broker, **ask**, then `--yes`.
4. Verify with `edis report`. Never resend an unclear transfer.

## Password and PIN change

- `password policy` shows the rules (live policy: 4-15 characters, at least 3 lowercase; ~360-day expiry,
  shown in `whoami`).
- `password change --generate --yes` (after the user confirms) creates a policy-compliant password and
  writes it to a 0600 file **before** sending; only the path is printed. Tell the user the path and that
  they must update every stored copy (env vars, secret manager) and then delete the file themselves.
- MeroShare replies HTTP 202 on success; any 2xx is success. The session stays valid and `whoami` shows
  the new expiry date, which is how to confirm an unclear result. If a new password is lost, the only
  recovery is "Forgot password" on the website.
- One account at a time: finish and verify (vault updated, login with the new value works) before the next.
- `pin change`: old PIN from `MEROSHARE_TXN_PIN`, new from `MEROSHARE_NEW_TXN_PIN` or prompts. Afterwards
  the user must update their stored PIN, or the next apply fails.

## Reading statuses

| Field | Value | Meaning |
|---|---|---|
| application `statusName` | `TRANSACTION_SUCCESS` | Submitted, block requested |
| detail `statusName` | `Unverified` | Waiting for the bank to block the amount (normal for a while) |
| detail `statusName` | `Verified` + remark `Amount Blocked` | Good |
| detail `statusName` | `Rejected` + `Low Balance` | Top up, then `ipo reapply` |
| detail `statusName` | `Alloted` / `Not Alloted` | Result; `receivedKitta` = units allotted |
| detail `meroshareRemark` | `Block Amount Status - Amount Released` | Not allotted; money released |
| application `action` | `reapply` / `edit` / empty | Which change the web app offers |

## Common requests → commands

- "Any IPO open?" → `ipo list` · "Did I get X?" → `ipo status X`
- "Apply 10 kitta in X" → preview → confirm → apply → `ipo status`
- "My application was rejected" → `ipo status X` → `ipo reapply X` (preview, confirm)
- "My shares / value" → `portfolio`; balances incl. pledged/frozen → `shares`
- "What did I buy/sell" → `transactions`; "my cost / WACC" → `wacc`; "capital gains term" → `holdings X`
- "I sold shares" → EDIS workflow · "Password expiring" → `whoami`, then password change workflow
- "Change my bank" → `bank requests`, `bank request-change` (preview, confirm)

## Troubleshooting

| Symptom | Fix |
|---|---|
| `not logged in` / `session expired` / HTTP 500 on a read | `login` once, then retry the read |
| `password must be changed` | Change it on meroshare.cdsc.com.np (login is blocked until then) |
| `account has expired` / `demat account has expired` | Renew on the website / contact the DP |
| `Invalid password. Attempts left: N` | Stored password is out of date; don't loop logins (lockout risk) |
| `several banks are linked` / `choose an account` | `--bank <code>` / `--account 1234` |
| `<scrip> has N open issues` | `--share-id <id>` from `ipo list` |
| Apply printed nothing and no application exists | Likely CRN for a different bank; ask which bank, apply once more |
| `confirmation needs an interactive terminal` | User runs it, or `--yes` after the user confirms |
| `no crn` / `no transaction pin` | User sets `MEROSHARE_CRN` / `MEROSHARE_TXN_PIN` |
| `Request Rejected` HTML | CDSC firewall; wait and retry a read, never a changing action |
