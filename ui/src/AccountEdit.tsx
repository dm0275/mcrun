import { FormEvent, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { AccountAction, AccountDetails, updateAccount } from './api';
import { Modal } from './Modal';

const labels = { role: 'Change role', suspend: 'Suspend account', reactivate: 'Reactivate account' };

interface AccountEditProps {
  target: AccountDetails;
  action: AccountAction;
  onCancel: () => void;
  onClose: () => void;
}

// Keep the original profile and its edit tag together until confirmation.
// Background refreshes must not retarget an open form to a replacement account.
export function AccountEdit({ target, action, onCancel, onClose }: AccountEditProps) {
  const client = useQueryClient();
  const [role, setRole] = useState(target.role);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [saved, setSaved] = useState(false);
  const title = labels[action];

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    const data = new FormData(event.currentTarget);
    setBusy(true);
    setError('');
    try {
      await updateAccount(target, action, String(data.get('currentPassword')), action === 'role' ? role : undefined);
      setSaved(true);
      void client.invalidateQueries({ queryKey: ['accounts'] });
      void client.invalidateQueries({ queryKey: ['account', target.username] });
      void client.invalidateQueries({ queryKey: ['access'] });
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not update this account.');
    } finally {
      setBusy(false);
    }
  }

  return <Modal ariaLabel={title} onClose={() => { if (!busy) onClose(); }}>
    <header className="modal-header">
      <h2 className="modal-title">{title}</h2>
      <button disabled={busy} onClick={onClose}>Close</button>
    </header>
    <div className="modal-body profile">
      {saved ? <p role="status">
        <strong>{target.username}</strong>
        {action === 'role' ? ` now has the ${role} role.${target.suspended ? ' The account remains suspended.' : ''}`
          : action === 'suspend' ? ' is suspended.' : ' can sign in again.'}
      </p> : <form onSubmit={submit}>
        <p><strong>{target.username}</strong> · {target.role}{target.suspended && ' · Suspended'}</p>
        {action === 'role' && <>
          <label>New role
            <select value={role} onChange={e => setRole(e.target.value)} disabled={busy}>
              <option value="player">Player</option>
              <option value="operator">Operator</option>
              <option value="creator">Creator</option>
            </select>
          </label>
          <p>Ownership and assignments stay in place. The new permissions and quotas apply immediately.
            {target.suspended && ' This account will remain suspended.'}</p>
          {role !== target.role && role === 'operator' && <p>By default, operators can control assigned servers and use enabled consoles.</p>}
          {role !== target.role && role === 'creator' && <p>By default, creators can provision servers and install executable mods.</p>}
          {role !== 'creator' && target.owned.length > 0 && <p>This user may lose access to servers they own.</p>}
        </>}
        {action === 'suspend' && <p>Block dashboard and API access. Running servers, ownership and assignments stay in place. This does not disconnect Minecraft players.</p>}
        {action === 'reactivate' && <p>Restore sign-in with the existing password and the current role. Previous sessions and links remain invalid.</p>}
        {action !== 'reactivate' && <p>All sessions and reset links for this user will be revoked.</p>}
        <label>Your administrator password
          <input type="password" name="currentPassword" required autoComplete="current-password" />
        </label>
        {error && <p role="alert" className="error">{error}</p>}
        <div className="profile-actions">
          <button type="button" onClick={onCancel} disabled={busy}>Cancel</button>
          <button className={action === 'suspend' ? 'danger-button' : 'btn-primary'}
            disabled={busy || (action === 'role' && role === target.role)}>
            {busy ? 'Saving…' : action === 'role' ? 'Save role' : title}
          </button>
        </div>
      </form>}
    </div>
  </Modal>;
}
