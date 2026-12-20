import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { worldAccess } from './api';

export function WorldAccess({ world }: { world: string }) {
  const [username, setUsername] = useState('');
  const client = useQueryClient();
  const queryKey = ['access', world];
  const list = useQuery({ queryKey, queryFn: () => worldAccess(world), retry: false, gcTime: 0 });
  const edit = useMutation({
    mutationFn: (change: { username: string; method: 'POST' | 'DELETE' }) => worldAccess(world, change),
    onSuccess: (data) => {
      client.setQueryData(queryKey, data);
      client.invalidateQueries({ queryKey: ['servers'] });
      setUsername('');
    },
  });

  return (
    <section aria-label="World access" className="world-connection">
      <h3>World access</h3>
      {list.isPending && <p role="status">Loading assignments…</p>}
      {list.error && <p role="alert" className="error">{list.error.message}</p>}
      {list.data && <>
        <p>Owner <strong>{list.data.owner || 'Unassigned'}</strong></p>
        <p className="muted">Assign an existing account. Its role determines what it can do here. Administrators already have access.</p>
        <form className="access-add" onSubmit={event => {
          event.preventDefault();
          if (username.trim()) edit.mutate({ username: username.trim(), method: 'POST' });
        }}>
          <label>Account username<input value={username} onChange={event => setUsername(event.target.value)}
            autoCapitalize="none" autoComplete="off" required /></label>
          <button className="btn-primary" disabled={edit.isPending || !username.trim()}>Grant access</button>
        </form>
        {edit.error && <p className="error" role="alert">{edit.error.message}</p>}
        {list.data.members.length === 0 && <p className="muted">No assigned accounts.</p>}
        {list.data.members.map(member => (
          <div className="access-row" key={member.username}>
            <span><strong>{member.username}</strong> · {member.role}</span>
            <button type="button" aria-label={`Remove ${member.username}`} disabled={edit.isPending}
              onClick={() => edit.mutate({ username: member.username, method: 'DELETE' })}>Remove</button>
          </div>
        ))}
      </>}
    </section>
  );
}
