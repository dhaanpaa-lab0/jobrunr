# Submitting jobs with curl

How to queue a job with `POST /api/jobs` for each authentication setup.
Which one applies depends on the **Authentication** page (or `JOBRUNR_AUTH_MODE`).

| Server mode | Ways to submit |
|---|---|
| None | No credentials. A tool with a submission password still needs it. |
| Shared static passwords | Operator or admin password (HTTP Basic), or the tool's submission password |
| OIDC | Bearer JWT with an operator or admin role, or the tool's submission password |

Examples use `BASE=https://jobs.example.com` and a tool called `RUN_PING` with an `args` map.
Set the variable first:

```sh
BASE=https://jobs.example.com
```

## Request and response

```sh
curl -sS -X POST "$BASE/api/jobs" \
  -H 'Content-Type: application/json' \
  -d '{"tool":"RUN_PING","args":{"host":"example.com"}}'
```

Success is `202 Accepted`:

```json
{"job_id":"k3x9a0q","status":"pending","run_at":null}
```

Body fields:

| Field | Meaning |
|---|---|
| `tool` | Tool name (required, case-insensitive) |
| `args` | Parameter values, keyed by parameter name |
| `run_at` | Optional start time, RFC 3339, e.g. `"2026-12-25T09:30:00Z"` |
| `delay_hours`, `delay_minutes` | Optional delay from now. Use `run_at` or a delay, not both. |
| `tool_password` | The tool's submission password (the `X-Tool-Password` header is preferred) |

A scheduled job returns `"status":"scheduled"` and its `run_at`.
The queued job records who submitted it in `submitted_by`.

## 1. No authentication

Use this only when the server is set to **None**. Every request is treated as an administrator
and the job is recorded as `submitted_by: "anonymous"`.

```sh
curl -sS -X POST "$BASE/api/jobs" -H 'Content-Type: application/json' \
  -d '{"tool":"RUN_PING","args":{"host":"example.com"}}'
```

## 2. Tool submission password

A tool can have its own submission password (set in the tool editor). Send it in the
`X-Tool-Password` header:

```sh
curl -sS -X POST "$BASE/api/jobs" \
  -H 'Content-Type: application/json' \
  -H 'X-Tool-Password: tool-pw-1' \
  -d '{"tool":"RUN_PING","args":{"host":"example.com"}}'
```

- It works in every server mode, including with authentication on, and needs no other credential.
- It only allows submitting **that tool**. It cannot read jobs, output or anything else.
- The job is recorded as `submitted_by: "tool-password"`.
- A tool with no submission password cannot be submitted this way once authentication is on.
- A missing or wrong password returns `401`.

## 3. Shared static passwords (HTTP Basic)

With **Shared static passwords**, send the **operator** (or admin) password as the Basic auth
password. The user name is ignored, so use anything.

```sh
curl -sS -X POST "$BASE/api/jobs" \
  -u ci:"$OPERATOR_PASSWORD" \
  -H 'Content-Type: application/json' \
  -d '{"tool":"RUN_PING","args":{"host":"example.com"}}'
```

- The job is recorded as `submitted_by: "static:operator"` (or `"static:admin"`).
- The **viewer** password gets `403`. A wrong password gets `401`, and repeated failures are throttled (`429`).
- Operators and admins do not need the tool's submission password.
- Keep the password out of shell history, for example `-u "ci:$(cat /run/secrets/jobrunr)"`.

## 4. OIDC bearer token (JWT)

With **OpenID Connect**, send a JWT from your identity provider:

```sh
curl -sS -X POST "$BASE/api/jobs" \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"tool":"RUN_PING","args":{"host":"example.com"}}'
```

The server accepts the token only if:

- it is signed by the configured issuer (RS256 keys come from the JWKS URL; HS256 is accepted only if enabled on the Authentication page, and is checked with the client secret) and has not expired,
- its `aud` claim matches the **API token audience** setting, which defaults to the **client ID**,
- the claim named by `ROLE_TYPE` contains the `ROLE_OPERATOR` or `ROLE_ADMIN` value.

The job is recorded under the token's `preferred_username`, `email`, `name` or `sub` (first one present).
A `viewer` token gets `403`, and an invalid token gets `401`.

### Getting a token for automation

How you get a token depends on the provider. Whatever you use, the token must have the audience
and role claim that Job Runner is configured to expect (see "Checking a token" below).
Provider-specific setup is in [DEX_SETUP.md](DEX_SETUP.md) and [AUTHENTIK_SETUP.md](AUTHENTIK_SETUP.md).

**Keycloak** (client credentials for a service account):

```sh
TOKEN=$(curl -sS -X POST "https://login.example.com/realms/main/protocol/openid-connect/token" \
  -d grant_type=client_credentials \
  -d client_id=jobrunr-ci \
  -d client_secret="$CLIENT_SECRET" | jq -r .access_token)
```

**authentik** (client credentials; the access token is a JWT):

```sh
TOKEN=$(curl -sS -X POST "https://authentik.example.com/application/o/token/" \
  -d grant_type=client_credentials \
  -d client_id="$CLIENT_ID" -d client_secret="$CLIENT_SECRET" \
  -d scope='openid profile' | jq -r .access_token)
```

**Dex** (latest Dex has no ordinary service-account flow; this uses the password grant with a
service user behind a connector that supplies groups, and sends the **`id_token`**, not the access token):

```sh
TOKEN=$(curl -sS -X POST "https://dex.example.com/token" \
  -u jobrunr:"$CLIENT_SECRET" \
  -d grant_type=password -d username=svc-ci@example.com -d password="$SERVICE_PASSWORD" \
  -d scope='openid groups email' | jq -r .id_token)
```

Dex also lists a `client_credentials` grant behind the feature flag
`DEX_CLIENT_CREDENTIAL_GRANT_ENABLED_BY_DEFAULT=true`, but its token claims are not documented,
so check that your version puts a role claim in the token before relying on it. Details are in [DEX_SETUP.md](DEX_SETUP.md).

### Checking a token

Many providers need an audience mapper, or you can set **API token audience** on the Authentication
page to the value the token already carries. Decode a token to see its claims:

```sh
echo "$TOKEN" | cut -d. -f2 | tr '_-' '/+' | base64 -d 2>/dev/null | jq .
```

## Scheduling

```sh
# in 30 minutes
curl -sS -X POST "$BASE/api/jobs" -u ci:"$OPERATOR_PASSWORD" -H 'Content-Type: application/json' \
  -d '{"tool":"RUN_PING","args":{"host":"example.com"},"delay_minutes":30}'

# at a fixed time
curl -sS -X POST "$BASE/api/jobs" -u ci:"$OPERATOR_PASSWORD" -H 'Content-Type: application/json' \
  -d '{"tool":"RUN_PING","args":{"host":"example.com"},"run_at":"2026-12-25T09:30:00Z"}'
```

## Checking a job

Reading jobs needs at least the **viewer** role, so use a Basic password or bearer token.
A tool submission password cannot read anything.

```sh
# status
curl -sS -u ci:"$OPERATOR_PASSWORD" "$BASE/api/jobs/k3x9a0q"

# output so far
curl -sS -u ci:"$OPERATOR_PASSWORD" "$BASE/api/jobs/k3x9a0q/output"
# -> {"job_id":"k3x9a0q","status":"complete","done":true,"lines":["..."]}

# newest jobs
curl -sS -u ci:"$OPERATOR_PASSWORD" "$BASE/api/jobs?limit=20"
```

Use `-H "Authorization: Bearer $TOKEN"` instead of `-u` in OIDC mode.
A CSV result (`GET /api/jobs/:id/csv`) needs the operator role.

A small script that submits and waits:

```sh
ID=$(curl -sS -X POST "$BASE/api/jobs" -u ci:"$OPERATOR_PASSWORD" -H 'Content-Type: application/json' \
  -d '{"tool":"RUN_PING","args":{"host":"example.com"}}' | jq -r .job_id)
until [ "$(curl -sS -u ci:"$OPERATOR_PASSWORD" "$BASE/api/jobs/$ID/output" | jq -r .done)" = true ]; do sleep 2; done
curl -sS -u ci:"$OPERATOR_PASSWORD" "$BASE/api/jobs/$ID/output" | jq -r '.status, .lines[]'
```

## Errors

| Status | Meaning |
|---|---|
| `202` | Queued |
| `400` | Bad body, bad `run_at` or delay, or the tool's command could not be built |
| `401` | No or wrong credentials, or the tool's submission password is missing or wrong |
| `403` | Credentials are valid but the role is too low (viewer submitting), or a cross-site `Origin` header was sent |
| `404` | Unknown tool or job |
| `429` | Too many failed attempts from your address; wait and retry |

Every error from `/api/` has a JSON body: `{"error":"..."}`.

Session cookies and CSRF tokens are for the browser UI only. Scripts should use one of the credentials above,
which are not affected by CSRF checks. Send no `Origin` header, which curl doesn't by default.
