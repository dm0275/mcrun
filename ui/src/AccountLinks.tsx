import { FormEvent, useEffect, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { AccountDetails, AccountSummary, inspectAccountLink, LinkAction, LinkInfo, listServers, manageAccountLink, redeemAccountLink } from './api';
import { CopyButton } from './CopyButton';
import { Modal } from './Modal';

export function accountStatus({ pending, linkExpires, suspended }: AccountSummary) {
  if (suspended) return 'Suspended';
  if (!linkExpires) return pending ? 'Invitation revoked' : 'Active';
  if (Date.now() >= linkExpires * 1000) return pending ? 'Invitation expired' : 'Reset expired';
  return pending ? 'Pending activation' : 'Reset pending';
}

const actionLabels: Record<LinkAction, string> = {
  invite: 'Create invitation', reissue: 'Reissue invitation', reset: 'Create reset link', revoke: 'Revoke link',
};

function InviteFields() {
  const [role, setRole] = useState('player');
  const worlds = useQuery({ queryKey: ['servers'], queryFn: listServers, retry: false });
  const available = worlds.data?.filter(world => world.metadata);
  return <>
    <label>Username
      <input name="invitee" required autoComplete="off" autoCapitalize="none" maxLength={32}
        pattern="[a-z0-9][a-z0-9_\-]{0,31}" aria-describedby="username-help" />
    </label>
    <p id="username-help" className="muted">Use 1–32 lowercase letters, digits, underscores or hyphens. Start with a letter or digit.</p>
    <label>Role
      <select name="role" value={role} onChange={e => setRole(e.target.value)}>
        <option value="player">Player</option>
        <option value="operator">Operator</option>
        <option value="creator">Creator</option>
      </select>
    </label>
    {role === 'creator' && <p className="muted">Creators can provision servers and install executable mods under the default policy.</p>}
    {role === 'operator' && <p className="muted">Operators can control assigned servers and use enabled consoles under the default policy.</p>}
    {worlds.isPending && <p role="status">Loading servers…</p>}
    {worlds.isError && <p role="alert">Could not load servers. You can assign access later.</p>}
    {available && available.length > 0 && <fieldset className="invite-worlds">
      <legend>Assign servers (optional)</legend>
      {available.map(({ worldName }) => <label key={worldName}>
        <input type="checkbox" name="world" value={worldName} />{worldName}
      </label>)}
    </fieldset>}
    <p className="muted">The recipient chooses a password. This invitation expires in 24 hours.</p>
  </>;
}

export function LinkDialog({ account, action, onClose }: {
  account?: AccountDetails; action: LinkAction; onClose: () => void;
}) {
  const client = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [result, setResult] = useState<{ username: string; url?: string; expires?: number }>();
  const text = useRef<HTMLElement>(null);
  const title = result ? (result.url ? 'Link ready' : 'Link revoked') :
    action === 'invite' ? 'Create user' : actionLabels[action];

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    const data = new FormData(event.currentTarget);
    const username = account?.username ?? String(data.get('invitee'));
    setBusy(true);
    setError('');
    try {
      const link = await manageAccountLink({
        action, username, currentPassword: String(data.get('currentPassword')),
        ...(action === 'invite' && { role: String(data.get('role')), worlds: data.getAll('world').map(String) }),
      }, account?.editTag);
      // The fragment stays out of HTTP request URLs, including proxy access logs.
      setResult({ username, url: link.token ? window.location.origin + '/#account=' + link.token : undefined, expires: link.expires });
      void client.invalidateQueries({ queryKey: ['accounts'] });
      void client.invalidateQueries({ queryKey: ['account', username] });
      void client.invalidateQueries({ queryKey: ['access'] });
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not update the account link.');
    } finally {
      setBusy(false);
    }
  }

  return <Modal ariaLabel={title} onClose={() => { if (!busy) onClose(); }}>
    <header className="modal-header">
      <h2 className="modal-title">{title}</h2>
      <button onClick={onClose} disabled={busy}>Close</button>
    </header>
    <div className="modal-body profile">
      {result ? (result.url && result.expires ? <>
        <p>Share this single-use {action === 'reset' ? 'reset link' : 'invitation'} privately with <strong>{result.username}</strong>.
          You won’t be able to view it again.</p>
        <code className="account-link" ref={text}>{result.url}</code>
        <p className="muted">Expires {new Date(result.expires * 1000).toLocaleString()}</p>
        <CopyButton text={text} label="Copy link" caption="Copy link" />
      </> : <p role="status">The previous link for <strong>{result.username}</strong> can no longer be used.</p>) :
      <form onSubmit={submit}>
        {action === 'invite' ? <InviteFields /> : <>
          <h3>{account?.username}</h3>
          {action === 'reset' && <p>This link expires in 30 minutes. Using it changes the password and ends all sessions for this user.</p>}
          {action === 'reissue' && <p>The new invitation expires in 24 hours. Existing assignments are preserved.</p>}
          {account?.linkExpires && <p>The previous link will stop working immediately.</p>}
        </>}
        <label>Your administrator password
          <input name="currentPassword" type="password" autoComplete="current-password" required />
        </label>
        {error && <p role="alert" className="error">{error}</p>}
        <button className={action === 'revoke' ? 'danger-button' : 'btn-primary'} disabled={busy}>
          {busy ? 'Saving…' : actionLabels[action]}
        </button>
      </form>}
    </div>
  </Modal>;
}

export function AcceptLink({ token }: { token: string }) {
  const [info, setInfo] = useState<LinkInfo>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState(false);
  useEffect(() => {
    if (!window.isSecureContext) {
      setError('Use HTTPS or localhost to set a password.');
      return;
    }
    const controller = new AbortController();
    inspectAccountLink(token, controller.signal).then(setInfo).catch(err => {
      if (!controller.signal.aborted) setError(err.message);
    });
    return () => controller.abort();
  }, [token]);

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    const data = new FormData(event.currentTarget);
    const password = String(data.get('password'));
    if (password !== data.get('confirmation')) {
      setError('Passwords do not match.');
      return;
    }
    setBusy(true);
    setError('');
    try {
      await redeemAccountLink(token, password);
      setDone(true);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not set password.');
    } finally {
      setBusy(false);
    }
  }

  return <main className="sign-in">
    <section className="app-shell">
      <header className="app-header">
        <h1 className="app-title"><span className="grass-block" aria-hidden="true" />mcrun</h1>
      </header>
      <div className="sign-in-body">
        {!info && !error && <p role="status">Checking link…</p>}
        {info && !done && <form onSubmit={submit}>
          <h2>{info.pending ? 'Activate account' : 'Reset password'}</h2>
          <p><strong>{info.username}</strong> · {info.role}</p>
          <input type="hidden" autoComplete="username" name="username" value={info.username} />
          <label>New password<input type="password" name="password" autoComplete="new-password" required /></label>
          <p className="muted">At least {info.minimumPasswordLength} characters, up to 1,024 bytes. No whitespace.</p>
          <label>Confirm new password<input type="password" name="confirmation" autoComplete="new-password" required /></label>
          <button className="btn-primary" disabled={busy}>{busy ? 'Saving…' : 'Set password'}</button>
        </form>}
        {error && <p role="alert" className="error">{error}</p>}
        {done && <p role="status">Password saved. Sign in with your new password.</p>}
        {(done || (!info && error)) && <button onClick={() => window.location.replace('/')}>Return to dashboard</button>}
      </div>
    </section>
  </main>;
}
