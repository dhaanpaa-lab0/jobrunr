# Using Dex with Job Runner

How to sign users in to Job Runner with [Dex](https://dexidp.io/) and how to get a token for scripts.
Written against the Dex docs on 2026-12-05. Items marked **verify** are not stated in the Dex docs, so check them on your Dex version.

## What you need to know first

- Dex is a federation layer. The **groups** that become Job Runner roles come from the **connector** a user logs in with (LDAP, GitHub, an upstream OIDC provider, ...).
  Dex's built-in local password database (`enablePasswordDB`, `staticPasswords`) has **no groups**, so users from it cannot be given a role. Use a connector that supplies groups for anything real.
- Dex puts a `groups` claim in the ID token only when the `groups` scope is requested. Job Runner's default scopes are `openid profile email`, so add `groups` in **Scopes**.
- Job Runner verifies a token's signature, issuer, expiry and audience. For Dex the audience is the **client ID**, which is Job Runner's default.

## 1. Dex configuration

In Dex's `config.yaml`:

```yaml
issuer: https://dex.example.com        # must be the URL Job Runner and browsers use, exactly

oauth2:
  skipApprovalScreen: true

staticClients:
  - id: jobrunr
    name: Job Runner
    secret: change-me-long-random       # or secretEnv: JOBRUNR_CLIENT_SECRET
    redirectURIs:
      - https://jobs.example.com/oidc/callback

connectors:
  - type: ldap
    id: ldap
    name: Company LDAP
    config:
      host: ldap.example.com:636
      bindDN: uid=dex,cn=users,dc=example,dc=com
      bindPW: ...
      userSearch:
        baseDN: cn=users,dc=example,dc=com
        filter: "(objectClass=person)"
        username: uid
        idAttr: uid
        emailAttr: mail
        nameAttr: name
        preferredUsernameAttr: uid
      groupSearch:
        baseDN: cn=groups,dc=example,dc=com
        filter: "(objectClass=group)"
        userMatchers:
          - userAttr: uid
            groupAttr: member
        nameAttr: name
```

Create three groups in your directory, for example `jobrunr-admin`, `jobrunr-operator` and `jobrunr-viewer`,
and put people in them. Any other connector that supplies groups (GitHub teams, an upstream OIDC provider with a groups claim, ...) works the same way.

Restart Dex and check `https://dex.example.com/.well-known/openid-configuration`.

## 2. Job Runner configuration

Open **Authentication**, choose **OpenID Connect** and fill in:

| Field | Value |
|---|---|
| Issuer URL | `https://dex.example.com` then press **Discover** |
| Client ID / secret | `jobrunr` / the secret from `staticClients` |
| Redirect URL | leave empty (it becomes `https://jobs.example.com/oidc/callback`, matching Dex) or set it to the same value |
| Scopes | `openid profile email groups` |
| `ROLE_TYPE` | `groups` |
| `ROLE_ADMIN` | `jobrunr-admin` |
| `ROLE_OPERATOR` | `jobrunr-operator` |
| `ROLE_VIEWER` | `jobrunr-viewer` |

Behind a reverse proxy set `JOBRUNR_PUBLIC_URL=https://jobs.example.com` so the redirect URL is built from the public address.
Job Runner sends PKCE (S256) and a nonce on every login. Dex ignores PKCE if it does not use it. **verify** that
`code_challenge_methods_supported` in Dex's discovery document lists `S256` if you want PKCE enforced by Dex.

Before you save, make sure at least one account really is in the admin group. If you lock yourself out, stop Job Runner and run `jobrunr auth reset`.

If sign-in says "your account has none of the roles", decode the ID token (see below) and compare its `groups` with the three role values. Values are case-sensitive.

### Seed from environment variables

The same settings can seed the first start (they are used only while no settings are stored; afterwards the web UI values win):

```sh
JOBRUNR_AUTH_MODE=oidc
JOBRUNR_PUBLIC_URL=https://jobs.example.com
JOBRUNR_OIDC_ISSUER=https://dex.example.com
JOBRUNR_OIDC_CLIENT_ID=jobrunr
JOBRUNR_OIDC_CLIENT_SECRET=change-me-long-random
JOBRUNR_OIDC_SCOPES="openid profile email groups"
JOBRUNR_OIDC_ROLE_TYPE=groups
JOBRUNR_OIDC_ROLE_ADMIN=jobrunr-admin
JOBRUNR_OIDC_ROLE_OPERATOR=jobrunr-operator
JOBRUNR_OIDC_ROLE_VIEWER=jobrunr-viewer
```

### Test browser sign-in

1. Open `https://jobs.example.com/` in a private window. You should be redirected to Dex.
2. Sign in as a member of `jobrunr-admin`. You land back in Job Runner and the navbar shows your name and `(admin)`.
3. Repeat as an operator and a viewer to check that the menus shrink (viewers only see History).

## 3. Getting a token for automation

Job Runner accepts a JWT as `Authorization: Bearer`. **Use the `id_token` from Dex's response**: its audience is the client ID, which matches Job Runner's default.
Dex does not issue long-lived service tokens by default, so pick one of these:

### Option A: password grant with a service user (works today, but deprecated by Dex)

Create a service user in the directory behind a groups-capable connector (for example an LDAP user in `jobrunr-operator`) and enable the grant in Dex:

```yaml
oauth2:
  grantTypes:
    - authorization_code
    - refresh_token
    - password
  passwordConnector: ldap          # the connector id; required for the password grant
```

Then:

```sh
TOKEN=$(curl -sS -X POST https://dex.example.com/token \
  -u jobrunr:"$CLIENT_SECRET" \
  -d grant_type=password \
  -d username=svc-ci@example.com \
  -d password="$SERVICE_PASSWORD" \
  -d scope='openid groups email' | jq -r .id_token)
```

Notes:
- `username` is whatever the connector expects (for LDAP, the attribute named by `userSearch.username`).
- The Dex docs say the password grant is not recommended (OAuth 2.0 Security BCP). Use a dedicated low-privilege account in the operator group, never an admin.
- The token expires (Dex's default `expiry.idTokens` is 24h). Fetch a fresh one per run.
- **verify** that `groups` is present in the token (see below). It depends on the connector.

### Option B: client credentials (newer Dex, behind a feature flag)

Recent Dex builds list a `client_credentials` grant for server-to-server use. The Dex docs say it **requires the environment variable
`DEX_CLIENT_CREDENTIAL_GRANT_ENABLED_BY_DEFAULT=true`**, and the grant must also be listed in `grantTypes`:

```yaml
oauth2:
  grantTypes:
    - authorization_code
    - refresh_token
    - client_credentials
```

```sh
TOKEN=$(curl -sS -X POST https://dex.example.com/token \
  -u jobrunr-ci:"$CLIENT_SECRET" \
  -d grant_type=client_credentials \
  -d scope='openid groups' | jq -r '.id_token // .access_token')
```

Caveats, because the Dex docs do not describe them:
- The release that added it, whether the response contains an `id_token`, and which claims it carries are **not documented**. Check your version's release notes.
- A client credentials token has no human behind it, so there is no connector to supply `groups`. **verify** whether your Dex version can put a role claim in it. If it cannot, Job Runner will refuse it with `403` because the role claim is missing, and you should use Option A or Option C.
- `oauth2.grantTypes` applies to the whole server, so enabling it makes the grant available to every confidential client. If you use a separate static client such as `jobrunr-ci`, the token's audience is that client ID, so set **API token audience** on Job Runner's Authentication page to `jobrunr-ci`.

### Option C: skip tokens for scripts

If scripts only need to submit jobs, the simplest and most robust choice is not to use Dex for them at all. With OIDC on, a tool's own submission password still works
(`X-Tool-Password`, see [JOB_SUBMIT_API.md](JOB_SUBMIT_API.md)), and it cannot do anything except submit that tool.

### Checking the token

```sh
echo "$TOKEN" | cut -d. -f2 | tr '_-' '/+' | base64 -d 2>/dev/null | jq '{iss, aud, exp, groups, email}'
```

It should show:
- `iss` equal to your Dex `issuer`,
- `aud` equal to the client ID used by Job Runner (if you got the token with a different client such as `jobrunr-ci`, set **API token audience** on the Authentication page to that client ID),
- a `groups` array containing one of your role values.

Then submit:

```sh
curl -sS -X POST https://jobs.example.com/api/jobs \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"tool":"RUN_PING","args":{"host":"example.com"}}'
```

## Troubleshooting

| Symptom | Cause |
|---|---|
| `invalid bearer token` (401) | Wrong issuer, expired, wrong audience, or you sent the `access_token` instead of the `id_token` |
| `403` role is too low / no role | `groups` missing (scope not requested, connector has no groups) or the value does not match a role setting exactly |
| Discover fails: "names issuer ..." | Dex's `issuer` differs from the URL you typed (scheme, host, port or path) |
| Redirect mismatch at Dex | `redirectURIs` must contain exactly `<public URL>/oidc/callback` |
| "code exchange failed" | Wrong client secret, or Job Runner cannot reach Dex's token endpoint |
| Locked out after saving | Stop Job Runner and run `jobrunr auth reset`, then configure again |
| Plain-http issuer rejected | Job Runner requires https, except for `localhost` and loopback addresses |

Docs: [Dex OAuth2 settings](https://dexidp.io/docs/configuration/oauth2/),
[connectors](https://dexidp.io/docs/connectors/ldap/),
[custom scopes and claims](https://dexidp.io/docs/configuration/custom-scopes-claims-clients/).
