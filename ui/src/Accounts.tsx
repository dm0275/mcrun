import { FormEvent, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { AccountAction, AccountDetails, changePassword, getAccount, listAccounts } from './api';
import { LinkDialog, accountStatus } from './AccountLinks';
import { AccountAccess, AccessMode } from './AccountAccess';
import { AccountEdit } from './AccountEdit';
import { Modal } from './Modal';
import './Accounts.css';

function provider(issuer: string) {
  return issuer === 'local' ? 'Local' : issuer;
}

export function Users({ onBack }: { onBack: () => void }) {
  const [creating, setCreating] = useState(false);
  const [search, setSearch] = useState('');
  const [role, setRole] = useState('');
  const [status, setStatus] = useState('');
  const [selected, setSelected] = useState<string>();
  const accounts = useQuery({
    queryKey: ['accounts'], queryFn: ({ signal }) => listAccounts(signal), retry: false, gcTime: 0,
  });
  const users = accounts.data?.filter(user =>
    (!status || status === (user.suspended ? 'suspended' : user.pending ? 'pending' : 'active')) &&
    (!role || user.role === role) && user.username.toLowerCase().includes(search.trim().toLowerCase()));
  return (
    <main className="app-shell users-page">
      <header className="app-header">
        <h1 className="app-title"><span className="grass-block" aria-hidden="true" />Users</h1>
        <button className="btn-primary" onClick={() => setCreating(true)}>Create user</button>
        <button onClick={onBack}>Back to servers</button>
      </header>
      <section className="users-body" aria-label="Account directory">
        <p className="muted">Select a user to manage their role, server access or sign-in. Manage administrators from the host CLI.</p>
        <div className="users-filters">
          <label>Search users<input type="search" placeholder="Username" value={search} onChange={e => setSearch(e.target.value)} /></label>
          <label>Role<select value={role} onChange={e => setRole(e.target.value)}>
            <option value="">All roles</option>
            <option value="admin">Admin</option>
            <option value="creator">Creator</option>
            <option value="operator">Operator</option>
            <option value="player">Player</option>
          </select></label>
          <label>Status<select value={status} onChange={e => setStatus(e.target.value)}>
            <option value="">All statuses</option>
            <option value="active">Active</option>
            <option value="pending">Pending activation</option>
            <option value="suspended">Suspended</option>
          </select></label>
        </div>
        {accounts.isPending && <p role="status">Loading users…</p>}
        {accounts.error && <p className="error" role="alert">{accounts.error.message}</p>}
        {users && !accounts.error && (users.length ? <div className="users-list">
          <div className="users-row muted"><span>Username</span><span>Role</span><span>Provider</span><span>Status</span></div>
          {users.map(user => (
            <button key={user.username} className="users-row" onClick={() => setSelected(user.username)}>
              <strong>{user.username}</strong><span>{user.role}</span><span>{provider(user.issuer)}</span><span className={user.suspended ? 'suspended-label' : undefined}>{accountStatus(user)}</span>
            </button>
          ))}
        </div> : <p role="status">No matching users.</p>)}
      </section>
      {creating && <LinkDialog action="invite" onClose={() => setCreating(false)} />}
      {selected && <AccountDialog username={selected} onClose={() => setSelected(undefined)} />}
    </main>
  );
}

const actions: Record<string, string> = {
  view: 'View', pack: 'Download packs', start: 'Start', stop: 'Stop', logs: 'Read logs',
  rcon: 'Use console', update: 'Edit settings', mods: 'Manage mods', access: 'Share', delete: 'Delete',
  create: 'Create servers', import: 'Import servers', upload: 'Upload files',
};

function Permissions({ capabilities }: Pick<AccountDetails, 'capabilities'>) {
  if (capabilities?.includes('*')) return <p>Full access to all servers.</p>;
  if (!capabilities?.length) return <p>No permissions granted.</p>;
  return <dl className="profile-list">
    {['', 'own', 'assigned'].map(scope => {
      const grants = capabilities.filter(c => (c.split('.')[1] ?? '') === scope);
      if (!grants.length) return null;
      return <div key={scope}>
        <dt>{scope === 'own' ? 'Owned servers' : scope === 'assigned' ? 'Assigned servers' : 'General'}</dt>
        <dd>{grants.map(c => actions[c.split('.')[0]] ?? c).join(', ')}</dd>
      </div>;
    })}
  </dl>;
}

function Resources({ quotas: q, usage, owned }: AccountDetails) {
  const measure = (value: number | null | undefined, limit: number, unit = '') =>
    (value == null ? 'Unavailable' : value.toLocaleString() + unit) +
    (limit ? ' / ' + limit.toLocaleString() + unit : ' · No limit');
  const storage = usage?.storageBytes;
  return <section>
    <h3>Resource usage</h3>
    <dl className="profile-list">
      <div><dt>Owned servers</dt><dd>{measure(usage?.owned, q.maxOwned)}</dd></div>
      <div><dt>Running servers</dt><dd>{measure(usage?.running, q.maxRunning)}</dd></div>
      <div><dt>Configured memory</dt><dd>{measure(usage?.memoryMiB, q.maxTotalMemoryMiB, ' MiB')}</dd></div>
      <div><dt>Memory limit per server</dt><dd>{q.maxMemoryMiB ? q.maxMemoryMiB.toLocaleString() + ' MiB' : 'No limit'}</dd></div>
      <div><dt>Storage</dt><dd>{measure(storage == null ? null : Math.ceil(storage / 1048576), q.maxStorageMiB, ' MiB')}</dd></div>
    </dl>
    {usage && usage.owned > owned.length && <p className="muted">Totals include servers hidden from this view.</p>}
  </section>;
}

function Profile({ account }: { account: AccountDetails }) {
  return <>
    <section>
      <h3>{account.username}</h3>
      <p className="muted">{account.role} · {provider(account.issuer)}</p>
    </section>
    <section>
      <h3>Server access</h3>
      <dl className="profile-list">
        <div><dt>Owned</dt><dd>{account.owned.join(', ') || 'None'}</dd></div>
        <div><dt>Assigned</dt><dd>{account.assigned.join(', ') || 'None'}</dd></div>
      </dl>
    </section>
    <section><h3>Role permissions</h3><Permissions capabilities={account.capabilities} /></section>
    <Resources {...account} />
  </>;
}

type DialogProps = { onClose: () => void } & (
  { username: string; onChanged?: never } | { username?: never; onChanged: () => void }
);

export function AccountDialog({ username, onClose, onChanged }: DialogProps) {
  const account = useQuery({
    queryKey: ['account', username], queryFn: ({ signal }) => getAccount(username, signal),
    retry: false, gcTime: 0, refetchOnWindowFocus: false,
  });
  const [link, setLink] = useState<{ account: AccountDetails; action: 'reissue' | 'reset' | 'revoke' }>();
  const [edit, setEdit] = useState<{ action: AccountAction; target: AccountDetails }>();
  const [access, setAccess] = useState<{ mode: AccessMode; target: AccountDetails }>();
  const [changing, setChanging] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const title = changing ? 'Change password' : onChanged ? 'My account' : 'Account details';
  function close() {
    if (!busy) onClose();
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || !onChanged) return;
    const data = new FormData(event.currentTarget);
    const next = String(data.get('newPassword'));
    if (next !== data.get('confirmation')) {
      setError('New passwords do not match.');
      return;
    }
    setBusy(true);
    setError('');
    try {
      // Keep credentials out of the query and mutation caches.
      await changePassword(String(data.get('currentPassword')), next);
      onChanged();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not change password.');
      setBusy(false);
    }
  }

  if (access) return <AccountAccess {...access} onClose={onClose} onCancel={() => setAccess(undefined)} />;
  if (edit) return <AccountEdit {...edit} onClose={onClose} onCancel={() => setEdit(undefined)} />;
  if (link) return <LinkDialog {...link} onClose={onClose} />;

  const target = account.data;
  return (
    <Modal ariaLabel={title} onClose={close}>
      <header className="modal-header">
        <h2 className="modal-title">{title}</h2>
        <button disabled={busy} onClick={close}>Close</button>
      </header>
      <div className="modal-body profile">
        {account.isPending && <p role="status">Loading account…</p>}
        {account.error && <p role="alert" className="error">{account.error.message}</p>}
        {account.data && !changing && <>
          {username && target && target.issuer === 'local' && target.role !== 'admin' && <section className="link-controls">
            <p className={target.suspended ? 'suspended-label' : undefined}>{accountStatus(target)}{target.linkExpires &&
              <span className="muted"> · {new Date(target.linkExpires * 1000).toLocaleString()}</span>}</p>
            <div className="profile-actions">
              {!target.pending && <button onClick={() => setEdit({ target, action: 'role' })}>Change role</button>}
              {target.linkExpires && <button onClick={() => setLink({ account: target, action: 'revoke' })}>Revoke link</button>}
              {target.pending ? <button onClick={() => setLink({ account: target, action: 'reissue' })}>Reissue invitation</button>
                : target.suspended ? <button className="btn-primary" onClick={() => setEdit({ target, action: 'reactivate' })}>Reactivate account</button>
                : <>
                  <button onClick={() => setLink({ account: target, action: 'reset' })}>Create reset link</button>
                  <button className="danger-button" onClick={() => setEdit({ target, action: 'suspend' })}>Suspend account</button>
                </>}
            </div>
            <div className="profile-actions">
              <button onClick={() => setAccess({ target, mode: 'assignments' })}>Manage assignments</button>
              {!target.pending && <button onClick={() => setAccess({ target, mode: 'ownership' })}>Transfer ownership</button>}
            </div>
          </section>}
          <Profile account={account.data} />
          {username && target && target.issuer === 'local' && target.role !== 'admin' &&
            <section><button className="danger-button" onClick={() => setAccess({ target, mode: 'delete' })}>Delete account</button></section>}
          {onChanged && account.data.issuer === 'local' &&
            <button className="btn-primary" onClick={() => setChanging(true)}>Change password</button>}
        </>}
        {changing && account.data && <form onSubmit={submit}>
          <input type="hidden" name="username" autoComplete="username" value={account.data.username} />
          <label>Current password<input type="password" name="currentPassword" autoComplete="current-password" required /></label>
          <label>New password<input type="password" name="newPassword" autoComplete="new-password" required aria-describedby="password-policy" /></label>
          <p className="muted" id="password-policy">At least {account.data.minimumPasswordLength} characters, up to 1,024 bytes. No spaces or other whitespace.</p>
          <label>Confirm new password<input type="password" name="confirmation" autoComplete="new-password" required /></label>
          <p>Changing your password signs you out on every device.</p>
          {error && <p className="error" role="alert">{error}</p>}
          <div className="profile-actions">
            <button type="button" disabled={busy} onClick={() => { setChanging(false); setError(''); }}>Cancel</button>
            <button className="btn-primary" disabled={busy}>{busy ? 'Saving…' : 'Save password'}</button>
          </div>
        </form>}
      </div>
    </Modal>
  );
}
