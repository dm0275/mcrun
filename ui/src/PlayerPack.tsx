import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { downloadPrismPack, getPackMods, PackSelection, savePackMods } from './api';
import { Modal } from './Modal';

export function PlayerPack({ world, disabled, canEdit }: { world: string; disabled?: boolean; canEdit: boolean }) {
  const [editing, setEditing] = useState(false);
  const [saved, setSaved] = useState(false);
  const download = useMutation({ mutationFn: () => downloadPrismPack(world) });
  const busy = disabled || download.isPending;

  return (
    <section className="world-connection" aria-label="Prism player pack">
      <h3>Prism player pack</h3>
      <p>In Prism Launcher, choose Add Instance → Import. The ZIP sets up Forge, the selected mods and the multiplayer address.</p>
      <div className="world-actions">
        <button type="button" className="btn-primary" disabled={busy} onClick={() => download.mutate()}>
          {download.isPending ? 'Preparing ZIP…' : 'Download Prism pack'}
        </button>
        {canEdit && <button type="button" disabled={busy} onClick={() => {
          setSaved(false);
          setEditing(true);
        }}>Choose pack mods</button>}
      </div>
      {disabled && <p>Finish saving or discard your server changes before preparing a pack.</p>}
      {saved && !disabled && <p role="status">Player pack updated. Download a new ZIP to get the changes.</p>}
      {download.error && <p role="alert">{download.error.message}</p>}
      {canEdit && editing && <PackEditor world={world} onClose={(changed) => {
        setEditing(false);
        setSaved(changed);
      }} />}
    </section>
  );
}

function PackEditor({ world, onClose }: { world: string; onClose: (changed: boolean) => void }) {
  const client = useQueryClient();
  const [draft, setDraft] = useState<PackSelection>();
  const query = useQuery({
    queryKey: ['pack-mods', world],
    queryFn: () => getPackMods(world),
    retry: false,
    gcTime: 0,
    refetchOnWindowFocus: false,
  });
  const pack = draft ?? query.data;
  const save = useMutation({
    mutationFn: (selection: PackSelection) => savePackMods(world, selection.updatedAt,
      selection.mods.filter((mod) => !mod.included).map((mod) => mod.name)),
    onSuccess: () => {
      client.invalidateQueries({ queryKey: ['servers'] });
      onClose(true);
    },
  });
  const cancel = () => { if (!save.isPending) onClose(false); };
  const [filter, setFilter] = useState('');
  const visible = pack?.mods.filter((mod) => mod.name.toLowerCase().includes(filter.trim().toLowerCase())) ?? [];

  return (
    <Modal ariaLabel="Choose pack mods" onClose={cancel}>
      <div className="modal-header">
        <h2 className="modal-title">Choose pack mods</h2>
        <button type="button" onClick={cancel} disabled={save.isPending}>Cancel</button>
      </div>
      <div className="pack-editor">
        <p>Checked mods go into the ZIP for {world}. These choices won’t change what runs on the server.</p>
        {query.isPending && <p role="status">Checking installed mods…</p>}
        {query.error && <p role="alert">{query.error.message}</p>}
        {pack && (
          <>
            <div className="mod-list-header">
              <strong>{pack.mods.filter((mod) => mod.included).length} of {pack.mods.length} included</strong>
              {pack.mods.some((mod) => (mod.serverOnly || mod.clientOptional) && mod.included) && (
                <button type="button" disabled={save.isPending} onClick={() => setDraft({
                  ...pack, mods: pack.mods.map((mod) =>
                    mod.serverOnly || mod.clientOptional ? { ...mod, included: false } : mod),
                })}>Exclude suggested mods</button>
              )}
            </div>
            {pack.mods.length > 0 && <input type="search" value={filter} placeholder="Filter pack mods"
              aria-label="Filter pack mods" onChange={(event) => setFilter(event.target.value)} />}
            <div className="mod-list prism-checklist">
              {visible.map((mod) => (
                <label className="checkbox-row" key={mod.name}>
                  <input type="checkbox" disabled={save.isPending} checked={mod.included}
                    onChange={(event) => {
                      const included = event.target.checked;
                      setDraft({ ...pack, mods: pack.mods.map((item) => item === mod ? { ...item, included } : item) });
                    }} />
                  <span>{mod.name}
                    {mod.serverOnly && <small>Server only · Modrinth reports no client support</small>}
                    {mod.clientOptional && <small>Possibly server only · Check client dependencies before excluding</small>}
                  </span>
                </label>
              ))}
              {!visible.length && <p>{pack.mods.length ? 'No matching mods.' : 'No active mods. The pack still includes Forge and the server address.'}</p>}
            </div>
            <p>Review dependencies and sharing permissions before distributing a pack. Server-only detection is incomplete.</p>
            {save.error && <p role="alert">{save.error.message}</p>}
            <button type="button" className="btn-primary" disabled={!draft || save.isPending}
              onClick={() => save.mutate(pack)}>{save.isPending ? 'Saving…' : 'Save pack settings'}</button>
          </>
        )}
      </div>
    </Modal>
  );
}
