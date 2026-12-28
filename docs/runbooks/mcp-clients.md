# Runbook: connect coding agents over MCP (M2)

Starpath serves the Model Context Protocol through the gateway's `/mcp` (Streamable HTTP). A coding agent or other MCP client connects in one of two ways:

- **stdio:** the client runs `starpath mcp serve`, which relays to the gateway with a stored credential. Use it on a machine with the `starpath` CLI.
- **Streamable HTTP:** the client connects to `http://<gateway>/mcp` itself, with an agent credential as a bearer token.

Both see only the tools, resources and prompts the credential allows: `get_health` (and the `starpath://status` resource) needs `health:read`. Every call goes through the gateway, so its permissions, rate limits, approvals and audit apply. `task smoke` connects both ways and calls `get_health` (TC-020). No step needs an AI provider.

First give the agent its own credential ([applications-and-agents.md](applications-and-agents.md), steps 3 and 4), with `health:read` at least.

## 1. Print the client configuration

```sh
starpath mcp config                      # in the deployment folder, or with --profile <name>
```

It prints both forms, ready to paste into the client's MCP settings: the stdio command and its arguments, and the HTTP URL with an `Authorization: Bearer <agent credential>` header. It never prints a credential: put the agent's in place of the placeholder, ideally through the client's secret or environment variable support.

## 2a. stdio, through `starpath mcp serve`

Store the agent's credential in a profile (asked for without echo; kept in the OS credential store):

```sh
starpath profile add weather-bot --url http://127.0.0.1:19480
```

Then configure the client to run:

```sh
starpath mcp serve --profile weather-bot
```

On the deployment's own host, `starpath mcp serve --config /path/to/deployment/starpath.yaml` uses the deployment folder's operator credential instead; give a coding agent its own credential where you can.

`mcp serve` speaks MCP on stdin and stdout, and logs to stderr (`--verbose` for more). It reads the tool list when it starts: restart it (restart the client's MCP server) after changing the credential's scopes. A removed scope is refused at once anyway, since the gateway checks every call.

## 2b. Streamable HTTP

Configure the client with:

- URL: `http://127.0.0.1:19480/mcp` (or your deployment's gateway URL with `/mcp`)
- Header: `Authorization: Bearer <agent credential>`

Use HTTPS for a gateway on another host; the credential is a bearer token.

## 3. Check it

```sh
starpath mcp test --profile weather-bot          # connects, lists tools, calls get_health
starpath mcp tools list --profile weather-bot    # what the credential may use, with hints
starpath mcp tools describe get_health --profile weather-bot
```

`mcp test` exits 0 when the call works, and warns when the deployment reports itself unhealthy. `--json` prints one `mcp-test-result.v1.json` document.

## Failures

| Symptom | Cause and fix |
|---|---|
| `AUTH_UNAUTHENTICATED` | The credential is unknown, revoked or expired. Issue a new one and `starpath profile add <name> --url … --force`. |
| `mcp test` says get_health isn't listed (`AUTH_FORBIDDEN`) | The credential lacks `health:read`. Issue one that holds it (an agent's scopes can't exceed its application's capabilities). |
| A tool is missing in the client | The credential lacks its scope, or `mcp serve` started before the scope was granted: restart it. |
| `DEPENDENCY_UNAVAILABLE` (exit 4) | The gateway or the mcp service doesn't answer. On the deployment's host: `starpath status`, then `starpath logs mcp` or `starpath logs gateway`. |
| A call answers `APPROVAL_REQUIRED` | The agent's action waits for an operator: [troubleshooting.md](troubleshooting.md#approvals). |
