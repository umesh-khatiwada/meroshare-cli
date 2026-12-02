# Command reference

```
meroshare-cli dp list [--search <text>] [--json]
meroshare-cli login (--dp <code|name> | --client-id <id>) --username <user>
meroshare-cli whoami [--json]
meroshare-cli logout
meroshare-cli portfolio [--json]
meroshare-cli bank list [--json]
meroshare-cli ipo list [--json]
meroshare-cli ipo status [scrip] [--json]
meroshare-cli ipo apply <scrip> --kitta N [--bank B] [--account LAST4] [--share-id ID] [--json] [--yes]
meroshare-cli timezone <timezone> [--date <format>]
meroshare-cli --version

meroshare-mcp            # MCP server over stdio
meroshare-mcp --version
```

Environment variables:

| Variable | Purpose |
|---|---|
| `MEROSHARE_PASSWORD` | Password for `login` (otherwise prompted without echo) |
| `MEROSHARE_CONFIG_DIR` | Directory for `session.json` (default: `$XDG_CONFIG_HOME/meroshare-cli`) |
| `MEROSHARE_DP` / `MEROSHARE_CLIENT_ID` / `MEROSHARE_USERNAME` | Credentials for the MCP `login` tool |
| `MEROSHARE_CRN` / `MEROSHARE_TXN_PIN` | CRN and transaction PIN for `ipo apply` (never flags) |
| `MEROSHARE_MCP_ALLOW_APPLY` | `1` registers the MCP apply tools (lets an MCP client move money) |
| `MEROSHARE_API_URL` | Override the API base URL (testing) |
