# Runbook: applications, agents and credentials (M2)

Applications are Starpath's clients; agents act for an application (or for the operator). Each calls the gateway with its own credential, and the gateway decides what each may do. This runbook registers them, issues and revokes credentials, and reads the audit trail. `task smoke` runs these commands (TC-020); approvals are in [troubleshooting.md](troubleshooting.md#approvals).

Run the `starpath` commands in the deployment folder, after `starpath up` ([setup.md](setup.md)). There they act as the deployment's **operator**, with the bootstrap credential `starpath init` wrote to `secrets/operator_token`. For a remote deployment, add a profile with an operator credential instead and pass `--profile <name>` ([Remote deployments](#remote-deployments)).

The gateway listens on `http://127.0.0.1:19480` (`network.bindAddress` and `gateway.port` in `starpath.yaml`). It is the only published port.

## 1. Create an application

```sh
starpath apps create weather-app --capability health:read
```

`--capability` lists the scopes the application's credentials and agents may hold (repeat it, or separate scopes with commas): `health:read`, `apps:read`, `apps:write`, `agents:read`, `agents:write`, `credentials:write`, `credentials:revoke`, `audit:read`, `metrics:read`. `approvals:decide` is for operators only. `--rps` and `--burst` set its rate limit; the defaults are `RATE_LIMIT_DEFAULT_RPS` (50) and `RATE_LIMIT_DEFAULT_BURST` (100).

## 2. Issue its credential

```sh
starpath apps keys create weather-app
```

The secret (`sp_app_…`) is printed **once**; Starpath keeps only its hash. Give it to the application, which sends it as `Authorization: Bearer <secret>`. Without `--scope` the credential holds all the application's capabilities. It expires after `CREDENTIAL_DEFAULT_TTL_DAYS` (90) unless you pass `--expires-at`.

Check it:

```sh
curl -H "Authorization: Bearer <secret>" http://127.0.0.1:19480/v1/whoami
curl -H "Authorization: Bearer <secret>" http://127.0.0.1:19480/v1/health
```

`whoami` names the application and the credential's scopes. A credential only ever sees its own principal.

## 3. Register an agent

```sh
starpath agents register weather-bot --app weather-app --scope health:read
```

An agent's scopes must be within its application's capabilities. `--require <action>` lists actions it may only request: they wait for an operator's approval ([Approvals](troubleshooting.md#approvals)).

Issue the agent's credential through the REST API (the CLI issues application credentials only; the console comes in M4). With the operator credential, from the deployment folder:

```sh
curl -X POST http://127.0.0.1:19480/v1/credentials \
  -H "Authorization: Bearer $(cat secrets/operator_token)" \
  -H "Content-Type: application/json" \
  -d '{"principalType": "agent", "principalId": "<agent ID>", "scopes": ["health:read"]}'
```

The answer holds the secret (`sp_agt_…`), once. To connect a coding agent with it, see [mcp-clients.md](mcp-clients.md).

## 4. Change what they may do

```sh
starpath apps permissions weather-app                                   # show
starpath apps permissions weather-app --set-capabilities health:read,audit:read
starpath apps permissions weather-app --rps 10 --burst 20
starpath apps permissions weather-app --status suspended                # active, suspended or retired
starpath agents permissions weather-bot --set-scopes health:read --require credentials.revoke
```

Changes apply from each credential's next request. A credential's own scopes can't be changed: narrowing the application narrows its credentials (they hold at most its current capabilities), and widening it doesn't widen existing ones. To give a credential new scopes, issue a new one and revoke the old one.

## 5. Revoke a credential

```sh
starpath apps keys list weather-app                 # IDs, prefixes, scopes; never secrets
starpath apps keys revoke <credential ID> --yes
```

Requests with it fail from the next one with `AUTH_UNAUTHENTICATED` (401); the principal's other credentials keep working. An operator's revocation runs at once. When an application or agent revokes another principal's credential, it waits for an operator's approval (`APPROVAL_REQUIRED_ACTIONS`, by default `credentials.revoke`): the command exits 5 with the pending request.

## 6. Read the audit trail

```sh
starpath agents audit --since 24h
starpath agents audit --action credentials.revoke --actor <principal ID>
```

Every privileged action is recorded with who did it, through which interface (REST, MCP, CLI) and the outcome. Applications and their agents see only their own application's records; operators see all.

## Failures

| Answer | Meaning |
|---|---|
| `AUTH_UNAUTHENTICATED` (401, exit 1) | No credential, a malformed or unknown one, or one that is revoked or expired. |
| `AUTH_FORBIDDEN` (403, exit 1) | The credential lacks the scope the request needs, e.g. `audit:read` for `/v1/audit`. |
| `APPROVAL_REQUIRED` (202, exit 5) | The action waits for an operator: [troubleshooting.md](troubleshooting.md#approvals). |
| `RATE_LIMITED` (429, exit 1) | The credential sent more than its application's rate limit; retry after `Retry-After` seconds. |

## Remote deployments

From any machine, add a profile with an operator credential (it is asked for without echo, and stored in the OS credential store, never in a file):

```sh
starpath profile add prod --url https://starpath.example.com
starpath apps list --profile prod
```

`starpath profile use prod` makes it the default outside deployment folders.
