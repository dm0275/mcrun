# Dashboard accounts and permissions

The dashboard and HTTP API require local sign-in. Each account has one role. MC Run checks that role against world ownership and assignments on each request. Joining Minecraft itself is separate from signing in to MC Run.

## First sign-in and upgrades

Use a build that includes the `admin` command. The older published images through v0.11.1 have no dashboard authentication. To try the current checkout, run `make rebuild` on your Docker host. Keep the management port on loopback. Use an [HTTPS reverse proxy](docker-architecture.md#connect-a-reverse-proxy-on-the-same-docker-host) for remote access.

Create an account from the directory containing `compose.yaml`. Replace `alex` with your username.

```bash
docker compose exec mcrun mcrun admin set alex
```

For a standalone binary, run `./mcrun admin set alex` with the same `MCRUN_DIR` and filesystem access as the API process. Use 1–32 lowercase letters, digits, underscores or hyphens, starting with a letter or digit. At the hidden prompt, enter a unique password with no spaces or other whitespace. The minimum is 15 characters by default and the maximum is 1024 bytes. Uppercase letters, digits and symbols are optional. Provisioning tools can pipe a single line to `admin set alex --password-stdin`. For Compose, use `exec -T` when piping.

Open [the local dashboard](http://127.0.0.1:8080) or your HTTPS address and sign in. There is no default account or public registration. An installation with zero accounts stays locked until a host operator creates one. Before restarting older worlds with RCON enabled, [update their console settings](docker-architecture.md#upgrade-rcon-worlds). Update scripts to [sign in to the API](backend/README.md#http-api) before upgrading. The host CLI continues to use local filesystem and Docker permissions.

## Roles and world access

| Role | Default permissions |
| --- | --- |
| `admin` | Manage all worlds, including legacy worlds, and assign access. No quotas. |
| `creator` | Create and import worlds. Manage, share and delete their own worlds. View connection details and download supported packs on assigned worlds. |
| `operator` | View, start, stop, read logs, use enabled RCON and download supported packs on assigned worlds. |
| `player` | See status and connection details and download supported packs on assigned worlds. |

Use [dashboard invitations](#invite-a-user-or-reset-a-password) to let non-admin users choose a password. You can also provision accounts from the Docker host. Each command prompts for a password.

```bash
docker compose exec mcrun mcrun account set robin --role creator
docker compose exec mcrun mcrun account set sam --role operator
docker compose exec mcrun mcrun account set lee --role player
```

To share a world, sign in as its creator or an administrator. Select the world, open **Access**, enter an existing username and choose **Grant access**. Use **Remove** to revoke the assignment. New assignments require a non-admin account with `view.assigned`. Suspended users can have access removed and can receive new assignments after reactivation. A creator assigned to another person's world cannot delete it. New worlds created through the API record the signed-in account as owner. Pre-existing and CLI-created worlds have no implicit owner. An admin can assign accounts to a world with saved metadata.

Only grant creator access to people you trust with executable mods and server configuration. An operator with RCON can run powerful game commands. Remove `rcon.assigned` from the operator capabilities if operators only need lifecycle controls, logs and downloads. Restrict host shell and Docker access separately. The host CLI can manage all worlds.

## My account and the user directory

Select your username in the dashboard header to open **My account**. You can see your role, authentication provider, owned and assigned servers, role permissions and quotas. The usage snapshot counts hidden worlds toward your totals without listing their names. Configured memory includes stopped worlds. A measurement marked **Unavailable** could not be verified.

To change your own local password, select **Change password**, enter your current password and confirm the new one. Saving ends all your sessions. Sign in again with the new password. Current-password checks share the sign-in attempt limit.

Administrators can also select **Users** to search by username, filter by role or status and inspect an account. Sharing a server does not grant access to the directory. Role policies and quotas are read-only in the dashboard. Managing administrators and granting the admin role require the host CLI.

## Invite a user or reset a password

1. Open the dashboard at the HTTPS address the recipient can reach. Sign in as an administrator and select **Users → Create user**.
2. Enter a username, choose **Player**, **Operator** or **Creator** and optionally select servers. Player is the default. Assigning a server leaves its owner unchanged.
3. Confirm your own administrator password and select **Create invitation**. Use **Copy link** and share the link privately. The link is shown once. MC Run does not send email.
4. The recipient opens the link, confirms the account name and sets a password. They can then sign in normally. Access uses the role and server assignments already saved on the pending account.

Invitations expire after 24 hours. Select a pending account to **Reissue invitation** or **Revoke link**. Revocation leaves the account pending and preserves the username and assignments. Reissuing replaces the old link. Use **Delete account** to remove an unwanted invitation and its assignments.

For an active non-admin account, select **Create reset link**. Reset links expire after 30 minutes. Issuing a link leaves the existing password and sessions in place. Using the link changes the password, ends all sessions and preserves ownership and assignments. Revoke a link if it was shared by mistake.

If another administrator changes the account or link while your form is open, close the form and reopen the account. Check the username, role and link status again before proceeding.

Anyone with a valid link can set the account password. Keep the entire link private, including the part after `#`. MC Run stores only a digest of the token and its expiry. The dashboard removes the fragment when opened. If you refresh before finishing, reopen the original link. Links can be used only once. Password and role changes invalidate outstanding links.

## Change a role or suspend access

Sign in as an administrator and select **Users**. Open an activated local player, operator or creator account. Confirm each change with your own administrator password. For pending accounts, use the invitation controls instead.

- **Change role** applies the selected role’s permissions and quotas. Ownership and assignments are preserved. A former creator may lose access to owned servers if the new role lacks the relevant permissions. A [player with a shorter password](#player-password-minimum) must first set a password of at least 15 characters.
- **Suspend account** blocks dashboard and API sign-in and prevents password recovery through links. Owned servers keep running, quota usage and assignments remain intact, and other users retain their own access. Minecraft connections are separate.
- **Reactivate account** restores sign-in with the existing password. You can change the role while the user is suspended without reactivating them. Select **Suspended** in the status filter to find these users.

Every successful change invalidates existing sessions and reset links. Reactivation never restores them. If the account has changed since you opened the form, reopen its details and review the current state before trying again.

### Host controls

The host CLI can suspend and reactivate local users, including administrators. The CLI refuses to suspend, remove or demote the last active administrator, including through `account set` with a different role. Before retiring an administrator, create or reactivate another one and verify that they can sign in. You can still reset the last administrator’s password with `admin set`. Changing a password or role from the CLI preserves suspension.

```bash
docker compose exec mcrun mcrun account suspend sam
docker compose exec mcrun mcrun account reactivate sam
```

Use a matching CLI and API build. Suspended credentials use a newer file format so older versions cannot authenticate them.

## Manage server assignments and ownership

In **Users**, open a local non-admin account. Confirm each change with your administrator password. If a server or account changed while the form was open, reopen the account to review the latest details.

- **Manage assignments** lets you select an available server to grant access or a currently assigned server to revoke access. Assignments use the account’s role permissions and grant no ownership. Pending users receive access on activation. Suspended users can have assignments removed. Creators can still share individual worlds through **Access**.
- **Transfer ownership** lets you select one of the user’s servers and choose another owner or leave it under administrator control. The previous owner loses ownership and the new owner no longer needs a separate assignment. Other users keep their assignments. To give an administrator-controlled server to a user, open the recipient’s account and choose the server under **Under administrator control**.

Eligible recipients are active local non-admin accounts with `create` and `view.own` (creators by default). MC Run checks configuration permissions for mods, mounts and RCON and verifies the resulting ownership, running server count, per-server and combined memory, and storage against the recipient’s quotas. Hidden servers count toward quotas. If MC Run cannot verify the inventory, check the server metadata on the host.

## Delete a non-admin account

1. Select **Users**, open the account and choose **Delete account**. Review the owned servers and assignments, including counts for hidden servers.
2. If the account owns servers, choose one eligible recipient for all of them or leave all of them under administrator control. To split visible servers across recipients, transfer them individually before deleting the account.
3. Type the username, enter your own administrator password and select **Delete account**. This permanently removes the local account, invalidates its sessions and links and clears its assignments. Running servers keep running. No worlds or save files are deleted. Recreating the username grants no previous access.

MC Run validates the full transfer before writing, replaces each server’s metadata individually and removes the account last. It attempts to restore earlier files if a write fails. After a host interruption or a rollback warning, verify ownership and assignments before retrying. Use **Suspend account** if you need a reversible way to disable sign-in.

## Change a role, reset a password or remove an account

```bash
docker compose exec mcrun mcrun account role sam player
docker compose exec mcrun mcrun account set sam --role player
docker compose exec mcrun mcrun account remove sam
```

The first command preserves the password. The second prompts for a new password and sets the specified role. Both preserve the account's identity. The legacy `admin set` shortcut grants the admin role by default. Removing an account leaves its worlds on disk under administrator control. Recreating its username gives the replacement a new identity with no inherited ownership or assignments.

Each change invalidates that user's sessions on the next request. **Sign out** ends the current session. Sessions expire after 12 hours or when the API restarts. After five failed sign-ins for one username, MC Run delays further attempts for that username by 30 seconds. Subsequent failures double the delay up to four minutes. A successful login or 15 minutes without another failure clears the count. The API allows two concurrent password checks across the instance. It rechecks the account after waiting for the provisioning lock and before saving downloaded mods.

## Player password minimum

To allow shorter passwords for dashboard players, add this field to the existing
`player` section of `MCRUN_DIR/.authorization.yaml` on the Docker host.
Use a build with this setting before editing the policy. Older builds reject
unknown fields.

```yaml
player:
  minPasswordLength: 8
```

The range is 8–15 characters. Omit the field for 15. Shorter passwords are
easier to guess. Keep the default when possible, particularly if players have
additional capabilities. Admin, creator and operator accounts always require
at least 15 characters. All roles reject whitespace, including tabs and spaces
at either end. The CLI and dashboard read the policy when setting a password.
Existing credentials continue working until reset.

A player with a password shorter than 15 characters needs a new password
before promotion. The player can change it in **My account** or use a reset link. On the host, use `mcrun account set lee --role operator` to set both
together while preserving the account identity and assigned worlds.

## Audit events

The API logs sign-ins, sign-outs, writes and failed requests as structured events with the HTTP status, action, authenticated identity and applicable world or target account. An access grant records the acting account, world and recipient. Invitations record the selected role and any validated server assignments. Account deletion records the ownership decision, affected visible servers and counts of hidden servers. Dashboard role changes record the administrator, target and requested role. Suspension, reactivation and deletion record the administrator and target. Transfers to another user also record the recipient. Audit events omit passwords, cookies, upload tokens and console command text. The host CLI logs successful account operations with the effective OS user ID on stderr. Capture the CLI output separately when you use Compose exec. Restrict access to these logs because they contain account and world names.

## Configure capabilities and quotas

The [example policy](authorization.example.yaml) matches the built-in defaults. For a new policy, copy it to the data directory on the Docker host. Use the same `MCRUN_DIR` as Compose. Edit the copy and restart the API.

```bash
cp -n docs/authorization.example.yaml "${MCRUN_DIR:-$HOME/.mcrun}/.authorization.yaml"
# Edit the copied file, then restart.
docker compose restart mcrun
```

Omitted roles and quota fields retain their defaults. A capabilities list replaces all grants for that role. Use `[]` to grant nothing. The admin role is fixed. Unknown fields, invalid capabilities and negative quotas prevent startup. The following policy allows creators to own one world and restricts operators to monitoring it.

```yaml
creator:
  quotas:
    maxOwned: 1
operator:
  capabilities: [view.assigned, logs.assigned]
```

- `create` provisions and starts new worlds and requires `view.own`. `import` permits Prism ZIP imports with `create` and `mods.own`. `upload` permits direct JAR uploads with mod access. Prism imports can include bundled JARs.
- Append `.own` or `.assigned` to `view`, `start`, `stop`, `logs`, `rcon`, `pack`, `update` and `mods`. World actions require visibility. `update` covers configuration, folders and LAN settings. Changing RCON settings also requires `rcon`. `mods` covers mod management and player pack configuration.
- `access.own` manages assignments. `delete.own` allows permanent deletion. Neither permission accepts the assigned scope.

Limits apply per owner, including when an operator starts a world. Hidden worlds still count. If saved world metadata is unreadable, inconsistent or missing alongside a Compose file, quota checks block provisioning, starts and edits for limited owners. An administrator should restore the affected metadata from backup. Zero disables an individual limit. The operator and player defaults have no quotas because they cannot provision worlds.

| Field | Creator default | What it limits |
| --- | ---: | --- |
| `maxOwned` | 3 | Total saved worlds |
| `maxRunning` | 2 | Concurrent active worlds |
| `maxMemoryMiB` | 6144 | Configured maximum Java heap per world |
| `maxTotalMemoryMiB` | 10240 | Combined configured maximum heap, including stopped worlds |
| `maxStorageMiB` | 51200 | Regular files under owned world directories during provisioning, configuration changes, uploads and starts |

Use whole numbers such as `3072M` or `3G` for heap settings. These checks govern management requests. Running games can grow their files, temporary uploads need extra disk space and Java can use memory beyond its heap. Use filesystem and container limits for hard resource isolation. Lowering a quota leaves existing data and running worlds intact.

## Storage and network access

- Each local account has an owner-only file named `.admin-<username>.json` in `MCRUN_DIR`. Include hidden files when backing up that directory. Anyone who can write to it can provision an administrator. Active accounts have a random salt and an Argon2id password hash. Pending accounts have no password yet. [OWASP password storage guidance](https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html)
- [SCS](https://github.com/alexedwards/scs) keeps sessions in memory in one Go process. The browser receives a host-only, Secure, HttpOnly, SameSite=Strict cookie. Keep the dashboard on a trusted hostname. Use HTTPS if your browser rejects secure cookies on loopback. Plain HTTP on a remote LAN address cannot be used for dashboard sign-in.
- The login page, its static assets and `/healthz` are public. Both `/servers` and `/api/servers` and their subroutes require a session and the relevant permissions, including logs, Prism downloads and uploads. Go checks cross-origin browser writes. The API ignores forwarded user and group headers.
- With Compose discovery enabled, a private volume shares a rotating token with the LAN announcer. The announcer can only read `GET /lan-worlds`. It has no access to password files or the Docker socket. Use the matching Compose files and image together.
- Game ports and RCON have separate access controls. MC Run generates a random RCON password when first enabled without a custom password and replaces the legacy default when saving settings. The web API omits RCON passwords from responses. Protect world metadata and generated Compose files, including backups, since they contain the credentials. See [RCON network settings](docker-architecture.md#upgrade-rcon-worlds).

## Future authentik integration

Local accounts are the only sign-in method in this release. No database or subscription is required. Ownership and assignments use the [issuer and subject pair](https://openid.net/specs/openid-connect-core-1_0.html#ClaimStability). The local issuer uses a stable account identifier. A future OIDC adapter can register its issuer for session validation and account lookup and use the same role policy and quota checks.

For authentik, map explicitly approved [group claims](https://docs.goauthentik.io/add-secure-apps/providers/property-mappings/) to MC Run roles after validating the OIDC response. Require an explicit admin grant. Keep world membership and ownership in MC Run. Extend the assignment picker to select an issuer and account, and require explicit linking before migrating any local grants. A matching username or email alone is insufficient. Keep the host CLI available for recovery.
