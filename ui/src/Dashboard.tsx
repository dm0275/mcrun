import { FormEvent, useEffect, useState } from 'react';
import { QueryClient, QueryClientProvider, useQuery, useQueryClient } from '@tanstack/react-query';
import { AccountDialog, Users } from './Accounts';
import App, { WorldLandscape } from './App';
import { Identity, getSession, signIn, signOut } from './api';

// Remount with an empty inventory and mutation cache on any account change.
function Workspace({ identity, error, busy, logout, onChanged }: {
  identity: Identity; error: string; busy: boolean; logout: () => void; onChanged: () => void;
}) {
  const [showUsers, setShowUsers] = useState(false);
  const [showProfile, setShowProfile] = useState(false);
  const [client] = useState(() => new QueryClient());
  useEffect(() => () => client.clear(), [client]);
  const admin = identity.role === 'admin';
  const account = (
    <div className="account">
      {error && <span className="error" role="alert">{error}</span>}
      {admin && <button type="button" onClick={() => setShowUsers(true)}>Users</button>}
      <button type="button" aria-label="My account" title="My account" onClick={() => setShowProfile(true)}>
        {identity.username ?? identity.subject} · {identity.role}
      </button>
      <button type="button" disabled={busy} onClick={logout}>Sign out</button>
    </div>
  );
  return <QueryClientProvider client={client}>
    {admin && showUsers ? <Users onBack={() => setShowUsers(false)} /> : <App account={account} identity={identity} />}
    {showProfile && <AccountDialog onClose={() => setShowProfile(false)} onChanged={onChanged} />}
  </QueryClientProvider>;
}

export default function Dashboard() {
  const client = useQueryClient();
  const session = useQuery({
    queryKey: ['session'],
    queryFn: getSession,
    retry: false,
    refetchInterval: (query) => query.state.data ? 60_000 : false,
  });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const [notice, setNotice] = useState('');

  useEffect(() => {
    const expire = () => {
      void client.cancelQueries({ queryKey: ['session'] });
      client.setQueryData(['session'], null);
    };
    window.addEventListener('mcrun:unauthorized', expire);
    return () => window.removeEventListener('mcrun:unauthorized', expire);
  }, [client]);

  async function login(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setNotice('');
    const data = new FormData(event.currentTarget);
    setBusy(true);
    setError('');
    try {
      await signIn(String(data.get('username')), String(data.get('password')));
      const result = await session.refetch();
      if (!result.data) setError('Could not start a session. Check that cookies are enabled.');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not sign in.');
    } finally {
      setBusy(false);
    }
  }

  async function logout() {
    setBusy(true);
    setError('');
    try {
      await signOut();
      await client.cancelQueries({ queryKey: ['session'] });
      client.setQueryData(['session'], null);
    } catch {
      setError('Could not sign out. Please try again.');
    } finally {
      setBusy(false);
    }
  }

  if (session.data) {
    return <Workspace identity={session.data} key={JSON.stringify([session.data.issuer, session.data.subject, session.data.role])}
      error={error} busy={busy} logout={logout} onChanged={() => {
        void client.cancelQueries({ queryKey: ['session'] });
        client.setQueryData(['session'], null);
        setError('');
        setNotice('Password changed. Sign in with your new password.');
      }} />;
  }

  return (
    <main className="sign-in">
      <section className="app-shell" aria-label="Dashboard sign-in">
        <header className="world-header">
          <WorldLandscape />
          <h1 className="app-title"><span className="grass-block" aria-hidden="true" />mcrun</h1>
        </header>
        <div className="sign-in-body">
          <h2>Dashboard sign-in</h2>
          {!window.isSecureContext ? (
            <p role="alert">Open the dashboard over HTTPS or on localhost to sign in securely.</p>
          ) : session.isPending ? (
            <p role="status">Checking session…</p>
          ) : session.isError ? (
            <>
              <p role="alert">Could not reach the dashboard API.</p>
              <button type="button" onClick={() => session.refetch()}>Try again</button>
            </>
          ) : (
            <form onSubmit={login}>
              {notice && <p role="status">{notice}</p>}
              <label>Username<input name="username" autoComplete="username" autoCapitalize="none" required /></label>
              <label>Password<input type="password" name="password" autoComplete="current-password" required /></label>
              {error && <p className="error" role="alert">{error}</p>}
              <button className="btn-primary" disabled={busy}>{busy ? 'Signing in…' : 'Sign in'}</button>
              <details>
                <summary>Need an account?</summary>
                <p>Ask an administrator for an invitation or password reset link. To provision the first admin, run this on the Docker host.</p>
                <code>docker compose exec mcrun mcrun admin set admin</code>
              </details>
            </form>
          )}
        </div>
      </section>
    </main>
  );
}
