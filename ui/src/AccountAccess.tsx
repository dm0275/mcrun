import { FormEvent, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { AccountDetails, changeAccountAccess, getAccountAccess } from './api';
import { Modal } from './Modal';

const titles = { assignments: 'Manage assignments', ownership: 'Transfer ownership', delete: 'Delete account' };
export type AccessMode = keyof typeof titles;

interface Props {
  target: AccountDetails;
  mode: AccessMode;
  onCancel: () => void;
  onClose: () => void;
}

function serverList(names: string[], hidden: number) {
  return [...names, ...(hidden ? [`${hidden} hidden`] : [])].join(', ') || 'None';
}

export function AccountAccess({ target, mode, onCancel, onClose }: Props) {
  const client = useQueryClient();
  const { username } = target;
  const { data, error, isPending } = useQuery({
    queryKey: ['account-access', username, target.editTag],
    queryFn: ({ signal }) => getAccountAccess(target, signal),
    // Freeze the reviewed inventory and its precondition until the form closes.
    retry: false, gcTime: 0, staleTime: Infinity, refetchOnReconnect: false, refetchOnWindowFocus: false,
  });
  const [world, setWorld] = useState('');
  const [destination, setDestination] = useState('');
  const [confirmation, setConfirmation] = useState('');
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState('');
  const [saved, setSaved] = useState('');
  const deleting = mode === 'delete';
  const assigning = mode === 'assignments';
  const adopting = mode === 'ownership' && data?.managed.includes(world);
  const revoking = assigning && data?.assigned.includes(world);
  const needsDestination = deleting ? !!(data?.owned.length || data?.hiddenOwned) : !assigning && !!world && !adopting;
  const hasChoices = data && (assigning ? data.available.length + data.assigned.length : data.owned.length + data.managed.length);
  const action = deleting ? 'delete' : assigning ? revoking ? 'revoke' : 'assign' : adopting ? 'adopt' : 'transfer';
  const labels = { delete: 'Delete account', revoke: 'Remove assignment', assign: 'Assign server', adopt: 'Transfer ownership', transfer: 'Transfer ownership' };
  const ready = (deleting ? confirmation === username : !!world) && (!needsDestination || !!destination);

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!data || busy || !ready) return;
    const password = String(new FormData(event.currentTarget).get('currentPassword'));
    setBusy(true);
    setFailure('');
    try {
      // Values are prefixed so that a local username can never stand for admin control.
      const recipient = needsDestination && destination.startsWith('user:') ? destination.slice(5) : undefined;
      await changeAccountAccess(username, data.tag, password, {
        action, world: deleting ? undefined : world, confirmation: deleting ? confirmation : undefined,
        disposition: needsDestination || deleting ? recipient ? 'transfer' : 'admin' : undefined, recipient,
      });
      setSaved(deleting ? `Deleted ${username}. All servers were preserved.`
        : assigning ? `${world} ${revoking ? 'removed from' : 'assigned to'} ${username}.`
        : `${world} is now under ${adopting ? username : recipient ?? 'administrator'} control.`);
      // The parent profile stays mounted behind the confirmation until Close.
      void client.invalidateQueries({ queryKey: ['account'], refetchType: deleting ? 'none' : 'active' });
      for (const key of ['accounts', 'servers', 'access']) {
        void client.invalidateQueries({ queryKey: [key] });
      }
    } catch (err) {
      setFailure(err instanceof Error ? err.message : 'Could not save changes.');
    } finally {
      setBusy(false);
    }
  }

  return <Modal ariaLabel={titles[mode]} onClose={() => { if (!busy) onClose(); }}>
    <header className="modal-header">
      <h2 className="modal-title">{titles[mode]}</h2>
      <button disabled={busy} onClick={onClose}>Close</button>
    </header>
    <div className="modal-body profile">
      {isPending && <p role="status">Checking server access…</p>}
      {error && <p role="alert" className="error">{error.message}</p>}
      {saved && <p role="status">{saved}</p>}
      {data && !saved && <form onSubmit={submit}>
        <p><strong>{username}</strong> · {target.role}{target.suspended && ' · Suspended'}{target.pending && ' · Pending'}</p>
        {deleting ? <>
          <p>This permanently deletes the account, ends its sessions and revokes all links and assignments.
            Servers and save files stay in place. Running servers keep running.</p>
          <dl className="profile-list">
            <div><dt>Owned servers</dt><dd>{serverList(data.owned, data.hiddenOwned)}</dd></div>
            <div><dt>Assignments to remove</dt><dd>{serverList(data.assigned, data.hiddenAssigned)}</dd></div>
          </dl>
        </> : hasChoices ? <>
          <label>Server
            <select value={world} required disabled={busy} onChange={e => { setWorld(e.target.value); setDestination(''); setFailure(''); }}>
              <option value="">Choose a server</option>
              {(assigning ? [
                { label: 'Available to assign', names: data.available }, { label: 'Currently assigned', names: data.assigned },
              ] : [
                { label: `Owned by ${username}`, names: data.owned }, { label: 'Under administrator control', names: data.managed },
              ]).map(group => group.names.length > 0 && <optgroup key={group.label} label={group.label}>
                {group.names.map(name => <option key={name} value={name}>{name}</option>)}
              </optgroup>)}
            </select>
          </label>
          {assigning && <p>{revoking ? `Remove access to ${world} for ${username}.` : 'Assignments grant the permissions of this role. Ownership stays the same.'}</p>}
          {adopting && <p>Transfer <strong>{world}</strong> from administrator control to <strong>{username}</strong>. Their permissions and quotas apply immediately.</p>}
        </> : <p role="status">No visible servers are eligible for this change.</p>}
        {needsDestination && <>
          <label>{deleting ? 'New owner for all owned servers' : 'New owner'}
            <select value={destination} required disabled={busy} onChange={e => { setDestination(e.target.value); setFailure(''); }}>
              <option value="">Choose a destination</option>
              <option value="admin">Leave under administrator control</option>
              {data.recipients.map(name => <option key={name} value={`user:${name}`}>{name}</option>)}
            </select>
          </label>
          <p>{deleting && data.hiddenOwned > 0 && 'This includes hidden servers. '}
            The previous owner loses access. Other users keep their assignments. Transfers must fit the new owner’s permissions and quotas.</p>
        </>}
        {deleting && <label>Type {username} to confirm deletion
          <input autoComplete="off" required disabled={busy} value={confirmation} onChange={e => setConfirmation(e.target.value)} />
        </label>}
        {(deleting || !!hasChoices) && <label>Your administrator password
          <input type="password" name="currentPassword" autoComplete="current-password" required disabled={busy} />
        </label>}
        {failure && <p role="alert" className="error">{failure}</p>}
        <div className="profile-actions">
          <button type="button" disabled={busy} onClick={onCancel}>Cancel</button>
          {(deleting || !!hasChoices) && <button disabled={busy || !ready} className={deleting ? 'danger-button' : 'btn-primary'}>
            {busy ? 'Saving…' : labels[action]}
          </button>}
        </div>
      </form>}
    </div>
  </Modal>;
}
