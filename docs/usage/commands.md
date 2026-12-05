# Command reference

Every command that prints data supports `--json`. Data goes to stdout, messages to stderr.
Commands marked ⚠ change something on MeroShare: they show a preview first and need a typed
confirmation on a terminal, or `--yes` when not interactive (`--json` without `--yes` is a dry run).

## Session and profile

```
meroshare-cli dp list [--search <text>] [--json]
meroshare-cli login (--dp <code|name> | --client-id <id>) --username <user>
meroshare-cli whoami [--json]
meroshare-cli profile [--json]                       # KYC detail: address, contact, bank (account masked)
meroshare-cli logout
meroshare-cli dashboard [--json]                     # issues closing soon, notices, expiry message
meroshare-cli activity [--from D] [--to D] [--page N] [--size N] [--json]
meroshare-cli payments [--from D] [--to D] [--page N] [--size N] [--csv FILE] [--json]
```

## Password and PIN ⚠

```
meroshare-cli password policy [--json]
meroshare-cli password change [--generate] [--save-to FILE] [--yes] [--json]
meroshare-cli pin change [--yes] [--json]
```

The old password comes from `MEROSHARE_PASSWORD` or a hidden prompt; the new one from
`MEROSHARE_NEW_PASSWORD`, a hidden prompt (typed twice) or `--generate`. A generated or env-supplied
new password is written to a `0600` file (default `$MEROSHARE_CONFIG_DIR/pending-password-<time>`)
**before** the request is sent, and the tool never deletes that file. Only its path is printed.
PINs come from `MEROSHARE_TXN_PIN` / `MEROSHARE_NEW_TXN_PIN` or hidden prompts. Any 2xx reply
(MeroShare answers `202`) is success; the request is never retried, and an unclear result tells you
to check `whoami` (password expiry) instead.

## IPOs

```
meroshare-cli ipo list [--all] [--json]
meroshare-cli ipo status [scrip] [--json]
meroshare-cli ipo history [scrip] [--json]           # old (pre-migration) applications
meroshare-cli ipo apply <scrip> --kitta N [--bank B] [--account LAST4] [--share-id ID] [--json] [--yes]   ⚠ money
meroshare-cli ipo reapply <scrip> [--kitta N] [--bank B] [--account LAST4] [--share-id ID] [--json] [--yes] ⚠ money
meroshare-cli ipo edit <scrip> [--kitta N] [--share-id ID] [--json] [--yes]                                ⚠ money
meroshare-cli ipo report-pdf <scrip|form-id> [-o FILE|-] [--old] [--force] [--json]
meroshare-cli ipo prospectus <scrip|share-id> [-o FILE|-] [--force] [--json]
```

`reapply` works only when MeroShare offers it (a rejected application, e.g. low balance). `edit`
works only when MeroShare offers it for a pending application. Both send one request, never retried.

## Holdings and reports

```
meroshare-cli portfolio [--json]
meroshare-cli shares [--scrip X] [--csv FILE | --pdf FILE] [--force] [--json]       # free / pledged / locked / frozen
meroshare-cli transactions [--scrip X | --from D --to D] [--page N] [--size N] [--csv FILE | --pdf FILE] [--json]
meroshare-cli pledge [--pledgee] [--scrip X] [--csv FILE | --pdf FILE] [--json]
meroshare-cli wacc [scrip] [--statement] [--csv FILE | --pdf FILE] [--json]
meroshare-cli wacc pending [--all] [--json]
meroshare-cli purchase history <scrip> [--id N] [--json]
meroshare-cli holdings [scrip] [--summary] [--json]                                   # short / long term
meroshare-cli demat-reversal [--from D] [--to D] [--csv FILE | --pdf FILE] [--json]
```

Downloaded files are written with mode `0600` and never overwrite an existing file without `--force`.

## EDIS (selling shares)

```
meroshare-cli edis check [--json]                    # WACC / purchase source and pool-account status
meroshare-cli edis pending [--json]                  # settlements waiting for your transfer
meroshare-cli edis show <settlement-id> [--json]
meroshare-cli edis transfer <settlement-id>... | --all [--yes] [--json]        ⚠ moves shares to your broker
meroshare-cli edis report [--from D] [--to D] [--status S] [--scrip X] [--settlement ID] [--migrated] [--json]
meroshare-cli edis nodel [--from D] [--to D] [--scrip X] [--json]
```

Each settlement is checked and then transferred with exactly one request, never retried. If one is
rejected or unclear, the rest are not sent. Verify with `edis report`.

## Banks

```
meroshare-cli bank list [--json]                     # linked banks
meroshare-cli bank requests [--json]                 # your bank-change requests
meroshare-cli bank banks | account-types [--json]
meroshare-cli bank branches <bank-code> [--json]
meroshare-cli bank request-change --bank B --branch BR --account-number N --account-type T [--yes] [--json]   ⚠
```

## Other

```
meroshare-cli timezone <timezone> [--date <format>]
meroshare-cli --version

meroshare-mcp            # MCP server over stdio
meroshare-mcp --version
```

## Environment variables

| Variable | Purpose |
|---|---|
| `MEROSHARE_PASSWORD` | Password for `login`, and the old password for `password change` |
| `MEROSHARE_NEW_PASSWORD` | New password for `password change` (saved to a 0600 file before sending) |
| `MEROSHARE_CRN` / `MEROSHARE_TXN_PIN` | CRN and transaction PIN for `ipo apply` / `reapply` / `edit` (never flags). The CRN belongs to one bank |
| `MEROSHARE_NEW_TXN_PIN` | New PIN for `pin change` |
| `MEROSHARE_CONFIG_DIR` | Directory for `session.json` and pending-password files (default: `$XDG_CONFIG_HOME/meroshare-cli`) |
| `MEROSHARE_DP` / `MEROSHARE_CLIENT_ID` / `MEROSHARE_USERNAME` | Credentials for the MCP `login` tool |
| `MEROSHARE_MCP_ALLOW_APPLY` | `1` registers the MCP apply / reapply / edit tools (moves money) |
| `MEROSHARE_MCP_ALLOW_EDIS` | `1` registers the MCP EDIS transfer tools (moves shares) |
| `MEROSHARE_MCP_ALLOW_ACCOUNT_CHANGES` | `1` registers the MCP password / PIN change tools (values are collected from you by the client, never by the model) |
| `MEROSHARE_API_URL` | Override the API base URL (testing) |
