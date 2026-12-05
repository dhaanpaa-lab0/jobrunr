# Using authentik with Job Runner

How to sign users in to Job Runner with [authentik](https://goauthentik.io/) and how to get a token for scripts.
Written against the authentik 2026.11 docs on 2026-12-05. Menu names can differ slightly between versions.
Items marked **verify** are not stated in the authentik docs, so check them in your instance.

## 1. authentik configuration

### Groups for the roles

Under **Directory > Groups** create three groups, for example `jobrunr-admin`, `jobrunr-operator` and `jobrunr-viewer`, and add users to them.
authentik's default `profile` scope returns the user's group names in the `groups` claim, and that is what Job Runner maps to roles.

### Application and provider

1. Go to **Applications > Applications > New Application** (or **Applications > Providers > New Provider**).
2. Name it `Job Runner`. Note the **slug** (for example `jobrunr`).
3. Choose **OAuth2/OIDC** as the provider type.
4. Settings that matter:

| Setting | Value |
|---|---|
| Client type | Confidential |
| Redirect URIs | Strict: `https://jobs.example.com/oidc/callback` |
| **Signing Key** | **Select one** (recommended; for example the self-signed certificate authentik generates). Without a signing key authentik signs with HS256 and the provider's client secret, which Job Runner only accepts if you turn on **Also accept HS256 tokens** (see below). |
| Scopes | `openid`, `profile`, `email` (the defaults) |
| Issuer mode | Each provider has a different issuer, based on the application slug (default) |
| Include claims in id_token | **On**, so `groups` is in the ID token and in API tokens |

5. Save, then copy the **Client ID** and **Client Secret** from the provider.
6. On the application, open **Policy / Group / User Bindings** and bind the three groups (or the users) so they may open the application.
   Users without a binding are denied by authentik before they ever reach Job Runner.

The URLs for slug `jobrunr` (your host in place of `authentik.example.com`):

| | URL |
|---|---|
| Issuer | `https://authentik.example.com/application/o/jobrunr/` (the trailing slash is part of it) |
| Discovery | `https://authentik.example.com/application/o/jobrunr/.well-known/openid-configuration` |
| Authorize | `https://authentik.example.com/application/o/authorize/` |
| Token | `https://authentik.example.com/application/o/token/` |
| Userinfo | `https://authentik.example.com/application/o/userinfo/` |
| JWKS | `https://authentik.example.com/application/o/jobrunr/jwks/` |

You normally do not type these: Job Runner's **Discover** button reads them.

### Optional: a dedicated roles claim

If you would rather not use authentik group names directly, create **Customization > Property Mappings > New Property Mapping** (OAuth2/OIDC scope mapping) with scope name `jobrunr`
and an expression that returns a dictionary, for example:

```python
return {"roles": [g.name for g in request.user.ak_groups.all()]}
```

Add it under **Scopes** on the provider, request `jobrunr` as a scope in Job Runner, and set `ROLE_TYPE` to `roles`. The default `groups` claim is simpler and is what this guide uses.

## 2. Job Runner configuration

Open **Authentication**, choose **OpenID Connect** and fill in:

| Field | Value |
|---|---|
| Issuer URL | `https://authentik.example.com/application/o/jobrunr/` then press **Discover** |
| Client ID / secret | from the provider |
| Redirect URL | leave empty (becomes `https://jobs.example.com/oidc/callback`) |
| Scopes | `openid profile email` |
| `ROLE_TYPE` | `groups` |
| `ROLE_ADMIN` | `jobrunr-admin` |
| `ROLE_OPERATOR` | `jobrunr-operator` |
| `ROLE_VIEWER` | `jobrunr-viewer` |

**No signing key on the provider?** Tick **Also accept HS256 tokens, verified with the client secret** (env: `JOBRUNR_OIDC_ALLOW_HS256=true`).
Job Runner then checks HS256 tokens with the client secret, which must be at least 32 characters (authentik's generated secrets are).
This applies to browser sign-in and to API tokens, and RS256 tokens from the JWKS stay accepted.
A signing key is still the better choice: with HS256 anyone who knows the client secret can mint valid tokens.

Behind a reverse proxy set `JOBRUNR_PUBLIC_URL=https://jobs.example.com`.
Make sure your own account is in the admin group before you save. If you lock yourself out, stop Job Runner and run `jobrunr auth reset`.

If sign-in says "your account has none of the roles", check the user is in one of the three groups and that the values match exactly (case-sensitive).

### Seed from environment variables

The same settings can seed the first start (used only while no settings are stored; afterwards the web UI values win):

```sh
JOBRUNR_AUTH_MODE=oidc
JOBRUNR_PUBLIC_URL=https://jobs.example.com
JOBRUNR_OIDC_ISSUER=https://authentik.example.com/application/o/jobrunr/
JOBRUNR_OIDC_CLIENT_ID=...
JOBRUNR_OIDC_CLIENT_SECRET=...
JOBRUNR_OIDC_ROLE_TYPE=groups
JOBRUNR_OIDC_ROLE_ADMIN=jobrunr-admin
JOBRUNR_OIDC_ROLE_OPERATOR=jobrunr-operator
JOBRUNR_OIDC_ROLE_VIEWER=jobrunr-viewer
```

### Test browser sign-in

1. Open `https://jobs.example.com/` in a private window. You are redirected to authentik.
2. Sign in as a member of `jobrunr-admin`. You return to Job Runner and the navbar shows your name and `(admin)`.
3. Repeat as an operator and a viewer to check the menus.

## 3. Getting a token for automation

authentik supports the OAuth2 **client credentials** grant for machine clients, and the access token is a signed JWT.
The authentik docs describe three ways to authenticate; the token endpoint is `POST /application/o/token/` with `application/x-www-form-urlencoded`.

### Option A: the provider's own client ID and secret

authentik creates a service account named `ak-<provider name>-client_credentials` for you.
**Add that account to the `jobrunr-operator` group** (Directory > Users, show service accounts), then:

```sh
TOKEN=$(curl -sS -X POST https://authentik.example.com/application/o/token/ \
  -d grant_type=client_credentials \
  -d client_id="$CLIENT_ID" \
  -d client_secret="$CLIENT_SECRET" \
  -d scope='openid profile' | jq -r .access_token)
```

The service account's settings cannot be changed. Anyone with the provider's client secret can then submit jobs, so treat the secret like an operator password.

### Option B: a named user with an app password

Better for several automations because each has its own identity and can be revoked on its own (and it appears in `submitted_by`):

1. Create a service-account user (Directory > Users > Create Service Account) and add it to `jobrunr-operator`.
2. Note its username and the **app password** token authentik generates for it.
3. Request a token:

```sh
TOKEN=$(curl -sS -X POST https://authentik.example.com/application/o/token/ \
  -d grant_type=client_credentials \
  -d client_id="$CLIENT_ID" \
  -d username=svc-ci \
  -d password="$APP_PASSWORD" \
  -d scope='openid profile' | jq -r .access_token)
```

authentik also accepts `client_secret=<base64 of username:token>` instead of the `username` and `password` fields.

Request the `profile` scope: the default `profile` mapping is what supplies `groups`. Custom claims from other scope mappings are only added if you list their scope names in `scope`.

### Check the token

```sh
echo "$TOKEN" | cut -d. -f2 | tr '_-' '/+' | base64 -d 2>/dev/null | jq '{iss, aud, exp, sub, groups}'
```

It should show:
- `iss` equal to `https://authentik.example.com/application/o/jobrunr/` (with the slash),
- `aud` equal to the client ID (**verify**: the audience is not stated in the authentik docs; if it is something else, set **API token audience** on the Authentication page to that value),
- a `groups` array containing a role value (if it is missing, check that **Include claims in id_token** is on and that `profile` is in the requested scope).

Then submit:

```sh
curl -sS -X POST https://jobs.example.com/api/jobs \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"tool":"RUN_PING","args":{"host":"example.com"}}'
```

Tokens expire; request a fresh one for each run or cache it until `exp`.

## Troubleshooting

| Symptom | Cause |
|---|---|
| `invalid bearer token` (401) | No signing key on the provider and HS256 not enabled in Job Runner, wrong issuer (missing trailing slash), expired, or a different audience |
| `403` role too low / no role | `groups` missing from the token, or the service account is not in an operator or admin group |
| Token endpoint answers `invalid_grant` | Wrong client ID/secret, wrong username or app password, or the provider is not used by an application the account may access |
| Redirect mismatch at authentik | The redirect URI must match exactly `<public URL>/oidc/callback` (strict mode) |
| Discover fails: "names issuer ..." | The issuer you typed differs from the one in the discovery document: copy it exactly, including the final `/` |
| authentik says you may not access the application | The user or group has no binding on the application |
| authentik shows "redirect URI mismatch" | The registered Redirect URI differs from `<public URL>/oidc/callback` |
| Locked out after saving | Stop Job Runner and run `jobrunr auth reset`, then configure again |
| Plain-http issuer rejected | Job Runner requires https, except for `localhost` and loopback addresses |

Docs: [authentik OAuth 2.0 provider](https://docs.goauthentik.io/add-secure-apps/providers/oauth2/),
[machine-to-machine authentication](https://docs.goauthentik.io/add-secure-apps/providers/oauth2/client_credentials/),
[property mappings](https://docs.goauthentik.io/add-secure-apps/providers/property-mappings/).
