# Dashboard authentication

The dashboard and HTTP API require a local administrator. Every administrator can manage every world, run RCON commands and delete data. Give each trusted person a separate account. Players can still join Minecraft and import a ZIP shared by an administrator without an MC Run account.

## First sign-in and upgrades

Use a build that includes the `admin` command. The older published images through v0.11.1 have no dashboard authentication. To try the current checkout, run `make rebuild` on your Docker host. Keep the management port on loopback. Use an [HTTPS reverse proxy](docker-architecture.md#connect-a-reverse-proxy-on-the-same-docker-host) for remote access.

Create an account from the directory containing `compose.yaml`. Replace `alex` with your username.

```bash
docker compose exec mcrun mcrun admin set alex
```

For a standalone binary, run `./mcrun admin set alex` with the same `MCRUN_DIR` and filesystem access as the API process. Use 1–32 lowercase letters, digits, underscores or hyphens, starting with a letter or digit. Enter a unique passphrase of at least 15 characters at the hidden prompt. Provisioning tools can pipe a single line to `admin set alex --password-stdin`. For Compose, use `exec -T` when piping.

Open [the local dashboard](http://127.0.0.1:8080) or your HTTPS address and sign in. There is no default account or public registration. An installation with zero accounts stays locked until a host operator creates one. Existing worlds need no conversion. Update scripts to [sign in to the API](backend/README.md#http-api) before upgrading. The host CLI continues to use local filesystem and Docker permissions.

## Reset or remove an administrator

Repeat `admin set` with the same username to reset a password. To remove access, run the following on the host.

```bash
docker compose exec mcrun mcrun admin remove alex
```

Both operations invalidate the affected account's sessions on the next request. **Sign out** ends the current session. All sessions expire after 12 hours or when the API restarts. MC Run limits sign-in attempts to 15 per minute across the instance, with at most two password checks running at once.

## Storage and network access

- Each administrator has an owner-only file named `.admin-<username>.json` in `MCRUN_DIR`. Include hidden files when backing up that directory. Anyone who can write to it can provision an administrator. The files hold a random salt and an Argon2id password hash. [OWASP password storage guidance](https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html)
- [SCS](https://github.com/alexedwards/scs) keeps sessions in memory in one Go process. The browser receives a host-only, Secure, HttpOnly, SameSite=Strict cookie. Keep the dashboard on a trusted hostname. Use HTTPS if your browser rejects secure cookies on loopback. Plain HTTP on a remote LAN address cannot be used for dashboard sign-in.
- The login page, its static assets and `/healthz` are public. Both `/servers` and `/api/servers` and their subroutes require admin access, including logs, Prism downloads and uploads. Go checks cross-origin browser writes. The API ignores forwarded user and group headers.
- With Compose discovery enabled, a private volume shares a rotating token with the LAN announcer. The announcer can only read `GET /lan-worlds`. It has no access to password files or the Docker socket. Use the matching Compose files and image together.
- Game ports and RCON have separate access controls. Restrict RCON at the network level and rotate old default passwords. The web API omits RCON passwords from responses. World metadata and the generated Compose files still contain them.

## Future OIDC and player access

Only local admin sign-in is implemented. The session records an issuer, subject and role. The API verifies that the local credential is current, then authorizes the request. A future OIDC callback can use the same session creation path after verifying the provider and mapping an identity to a role.

Use the [issuer and subject pair](https://openid.net/specs/openid-connect-core-1_0.html#ClaimStability) as the external account key. Require an explicit administrator grant. Never link a local account solely by matching an email or display name. Keep the host CLI available for recovery. For OIDC, use the authorization code flow with PKCE, a one-time state and nonce, and provider-specific issuer verification. Handle the cross-site callback separately from the strict dashboard cookie.

| Provider | Fit for MC Run |
| --- | --- |
| [Authelia](https://www.authelia.com/) | A lightweight self-hosted choice for an existing reverse proxy. Its [client configuration](https://www.authelia.com/configuration/identity-providers/openid-connect/clients/) supports PKCE. |
| [authentik](https://goauthentik.io/pricing/) | A good fit for centrally managing people, groups and applications through an admin UI. The free edition includes [OIDC with PKCE](https://docs.goauthentik.io/add-secure-apps/providers/oauth2/). Its [Compose installation](https://docs.goauthentik.io/install-config/install/docker-compose/) uses PostgreSQL and calls for a host with at least two CPU cores and 2 GB of RAM. |

Keep management routes admin-only. A player feature should provide separate, read-only responses for explicitly assigned worlds, with just the display name, connection address and approved pack download. Check the world grant on every download and keep pack settings, filesystem paths, console output and server mutations private.
