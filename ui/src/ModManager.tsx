import { useEffect, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import {
  ModSpec, ModTarget, ModrinthProject, ServerMetadata, modVersions, searchMods,
} from './api';
import { Modal } from './Modal';
import './ModManager.css';

export interface ModSelection {
  mods: ModSpec[];
  files: File[];
  disabledPrismMods: string[];
  expectedUpdatedAt?: string;
}

export function initialMods(meta?: ServerMetadata): ModSelection {
  return {
    mods: meta?.mods ?? [],
    files: [],
    disabledPrismMods: meta?.disabledPrismMods ?? [],
    expectedUpdatedAt: meta?.updatedAt,
  };
}

interface ManagerProps {
  allowUpload: boolean;
  loader: string;
  version: string;
  selection: ModSelection;
  metadata?: ServerMetadata;
  busy: boolean;
  onChange: (next: ModSelection) => void;
}

export function ModManager({ allowUpload, loader, version, selection, metadata, busy, onChange }: ManagerProps) {
  const [adding, setAdding] = useState(false);
  const [filter, setFilter] = useState('');
  const { mods, files, disabledPrismMods } = selection;
  const supported = loader === 'forge' || loader === 'fabric';
  const gameVersion = version.trim().replace(/^(forge|fabric)-/i, '') || '1.20.1';

  const rows = [
    ...mods.map((mod, i) => ({
      key: mod.source + ":" + (mod.fileName || mod.modrinth?.projectId || mod.curseforge?.projectId),
      name: mod.name || mod.fileName || `Project #${mod.curseforge?.projectId}`,
      source: mod.source === 'modrinth' ? 'Modrinth' : mod.source === 'local' ? 'Local' : 'CurseForge',
      detail: mod.modrinth?.version || (mod.curseforge?.fileId ? `File ${mod.curseforge.fileId}` : ''),
      disabled: mod.disabled,
      toggle: mod.fileName ? () => onChange({
        ...selection, mods: mods.map((m, index) => i === index ? { ...m, disabled: !m.disabled } : m),
      }) : null,
      remove: () => onChange({ ...selection, mods: mods.filter((_, index) => index !== i) }),
    })),
    ...files.map((file, i) => ({
      key: "upload:" + file.name, name: file.name, source: 'Local', detail: 'Ready to upload', disabled: false, toggle: null,
      remove: () => onChange({ ...selection, files: files.filter((_, index) => index !== i) }),
    })),
    ...(metadata?.importedMods ?? []).map((name) => ({
      key: 'prism:' + name, name, source: 'Prism', detail: 'Bundled', disabled: disabledPrismMods.includes(name), remove: null,
      toggle: () => onChange({
        ...selection,
        disabledPrismMods: disabledPrismMods.includes(name)
          ? disabledPrismMods.filter((item) => item !== name)
          : [...disabledPrismMods, name],
      }),
    })),
  ];
  const visible = rows.filter((row) => [row.name, row.source, row.detail].some((value) =>
    value.toLowerCase().includes(filter.trim().toLowerCase())))
    .sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }));

  return (
    <section className="mod-manager" aria-label="Mod manager">
      <div className="mod-list-header">
        <h3>Mods <span className="pill">{rows.length}</span></h3>
        <button type="button" className="btn-primary" disabled={busy || !supported}
          onClick={() => setAdding(true)}>Add mods</button>
      </div>
      {!supported && <p className="muted">{rows.length && !metadata
        ? 'Remove the selected mods or choose Forge or Fabric to create this server.'
        : 'Choose Forge or Fabric to add mods.'}</p>}
      {supported && !rows.length && <p className="muted">Search Modrinth{allowUpload ? ' or upload local JAR files' : ''}.</p>}
      {rows.length > 0 && (
        <>
          <input type="search" value={filter} placeholder="Filter by name or source" aria-label="Filter mods"
            onChange={(e) => setFilter(e.target.value)} />
          <ul className="mod-rows">
            {visible.map((row) => (
              <li key={row.key}>
                <div className="mod-info">
                  <strong>{row.name}</strong>
                  <small>{row.source}{row.detail && ' · ' + row.detail}{row.disabled && ' · Disabled'}</small>
                </div>
                {row.toggle && <button type="button" disabled={busy} onClick={row.toggle}
                  aria-label={`${row.disabled ? 'Enable' : 'Disable'} ${row.name}`}>
                  {row.disabled ? 'Enable' : 'Disable'}
                </button>}
                {row.remove && <button type="button" className="danger-button" disabled={busy}
                  aria-label={`Remove ${row.name}`} onClick={row.remove}>Remove</button>}
              </li>
            ))}
          </ul>
          {!visible.length && <p className="muted">No matching mods.</p>}
        </>
      )}
      {adding && (
        <AddMods allowUpload={allowUpload} target={{ loader, gameVersion }} selection={selection}
          onClose={() => setAdding(false)}
          onAdd={(next) => {
            onChange(next);
            setFilter('');
            setAdding(false);
          }} />
      )}
    </section>
  );
}

interface AddProps {
  allowUpload: boolean;
  target: ModTarget;
  selection: ModSelection;
  onClose: () => void;
  onAdd: (next: ModSelection) => void;
}

function AddMods({ allowUpload, target, selection, onClose, onAdd }: AddProps) {
  const [source, setSource] = useState<'Modrinth' | 'Upload files'>('Modrinth');
  const [mods, setMods] = useState<ModSpec[]>([]);
  const [files, setFiles] = useState<File[]>([]);
  const [error, setError] = useState('');
  const [dragging, setDragging] = useState(false);
  const picker = useRef<HTMLInputElement>(null);
  const count = files.length + mods.length;
  const tooMany = count + selection.files.length + selection.mods.filter((m) => !m.fileName).length > 100;

  function addFiles(incoming: FileList) {
    const names = new Set([...selection.files, ...files].map((file) => file.name.toLowerCase()));
    selection.mods.forEach((mod) => mod.fileName && names.add(mod.fileName.toLowerCase()));
    const next = [...files];
    for (const file of Array.from(incoming)) {
      if (!/\.jar$/i.test(file.name) || !file.size) return setError(`Choose a non-empty JAR file instead of ${file.name}.`);
      if (names.has(file.name.toLowerCase())) return setError(`${file.name} is already selected.`);
      names.add(file.name.toLowerCase());
      next.push(file);
    }
    if (next.length + selection.files.length > 100) return setError('Upload up to 100 files at a time.');
    setError('');
    setFiles(next);
  }

  return (
    <Modal ariaLabel="Add mods" onClose={onClose}>
      <div className="modal-header">
        <div>
          <p className="modal-eyebrow">Minecraft {target.gameVersion} · <span className="server-type">{target.loader}</span></p>
          <h3 className="modal-title">Add mods</h3>
        </div>
        <button type="button" aria-label="Close" className="icon-button" onClick={onClose}>×</button>
      </div>
      <div className="server-edit-tabs" role="group" aria-label="Mod source">
        {(['Modrinth', 'Upload files'] as const).filter(name => allowUpload || name !== 'Upload files').map((name) =>
          <button type="button" key={name} aria-pressed={name === source} onClick={() => setSource(name)}>{name}</button>)}
        <button type="button" disabled>CurseForge · Deferred</button>
      </div>
      <div className="mod-picker">
        {source === 'Modrinth' ? (
          <Catalog target={target} existing={selection.mods} added={mods} setAdded={setMods} />
        ) : (
          <>
            <div className={`mod-drop${dragging ? ' dragging' : ''}`}
              onDragOver={(e) => { e.preventDefault(); setDragging(true); }}
              onDragLeave={() => setDragging(false)}
              onDrop={(e) => { e.preventDefault(); setDragging(false); addFiles(e.dataTransfer.files); }}>
              <strong>Drop JAR files here</strong>
              <input type="file" hidden multiple ref={picker} accept=".jar" aria-label="Local JAR files"
                onChange={(e) => {
                  if (e.target.files) addFiles(e.target.files);
                  e.target.value = '';
                }} />
              <button type="button" onClick={() => picker.current?.click()}>Browse files</button>
            </div>
            <p className="helper-text">Only install mods you trust. JAR files run code on your server.</p>
            {error && <p role="alert" className="error">{error}</p>}
          </>
        )}
        {tooMany && <p role="alert" className="error">Add up to 100 mods at a time.</p>}
        {count > 0 && (
          <ul className="mod-rows" aria-label="Selected mods">
            {mods.map((mod) => <li key={mod.modrinth?.projectId}>
              <div className="mod-info"><strong>{mod.name}</strong><small>Modrinth · {mod.modrinth?.version}</small></div>
              <button type="button" aria-label={`Remove ${mod.name}`} onClick={() => setMods(mods.filter((m) => m !== mod))}>Remove</button>
            </li>)}
            {files.map((file) => <li key={file.name}>
              <div className="mod-info"><strong>{file.name}</strong><small>Local · {(file.size / 1048576).toFixed(2)} MiB</small></div>
              <button type="button" aria-label={`Remove ${file.name}`} onClick={() => setFiles(files.filter((f) => f !== file))}>Remove</button>
            </li>)}
          </ul>
        )}
      </div>
      <div className="server-edit-actions">
        <button type="button" onClick={onClose}>Cancel</button>
        <button type="button" className="btn-primary" disabled={!count || tooMany}
          onClick={() => onAdd({ ...selection, mods: [...selection.mods, ...mods], files: [...selection.files, ...files] })}>
          Add {count || ''} {count === 1 ? 'mod' : 'mods'}
        </button>
      </div>
    </Modal>
  );
}

function Catalog({ target, existing, added, setAdded }: {
  target: ModTarget;
  existing: ModSpec[];
  added: ModSpec[];
  setAdded: (mods: ModSpec[]) => void;
}) {
  const [input, setInput] = useState('');
  const [query, setQuery] = useState('');
  const [project, setProject] = useState<ModrinthProject>();
  const [version, setVersion] = useState('');
  useEffect(() => {
    const timer = window.setTimeout(() => setQuery(input.trim()), 350);
    return () => window.clearTimeout(timer);
  }, [input]);

  const search = useQuery({
    queryKey: ['modrinth', 'search', target, query],
    queryFn: ({ signal }) => searchMods(target, query, signal),
    enabled: !!query && query === input.trim(),
    staleTime: 60000, retry: false, refetchOnWindowFocus: false,
  });
  const versions = useQuery({
    queryKey: ['modrinth', 'versions', target, project?.project_id],
    queryFn: ({ signal }) => modVersions(target, project!.project_id, signal),
    enabled: !!project,
    staleTime: 60000, retry: false, refetchOnWindowFocus: false,
  });
  const selected = version ? versions.data?.find((v) => v.id === version)
    : versions.data?.find((v) => v.version_type === 'release');
  const searching = input.trim() !== query || search.isFetching;
  return (
    <>
      <input type="search" aria-label="Search Modrinth" placeholder="Search Modrinth or paste a project URL"
        maxLength={256} value={input} onChange={(event) => {
          setInput(event.target.value);
          setProject(undefined);
        }} />
      {!input.trim() ? <p className="muted">Find mods for this loader and Minecraft version. Add required dependencies separately.</p>
        : searching ? <p role="status">Searching Modrinth…</p>
        : search.error ? <p role="alert" className="error">{search.error.message}</p>
        : search.data?.length === 0 ? <p className="muted">No compatible mods found.</p>
        : <ul className="mod-rows catalog-results">
          {search.data?.map((hit) => {
            const chosen = [...existing, ...added].some((m) => m.modrinth?.projectId === hit.project_id);
            return (
              <li key={hit.project_id}>
                <div className="mod-info"><strong>{hit.title}</strong><small>{hit.description}</small></div>
                {project?.project_id === hit.project_id ? (
                  <div className="version-choice">
                    {versions.isPending ? <p>Loading versions…</p>
                      : versions.error ? <p role="alert" className="error">{versions.error.message}</p>
                      : !versions.data.length ? <p>No compatible versions found.</p>
                      : <>
                        <select aria-label="Mod version" value={selected?.id ?? ''} onChange={(e) => setVersion(e.target.value)}>
                          {!selected && <option value="">Choose a prerelease</option>}
                          {versions.data.map((v) => <option key={v.id} value={v.id}>{v.version_number} · {v.version_type}</option>)}
                        </select>
                        <button type="button" disabled={!selected} onClick={() => {
                          if (!selected) return;
                          setAdded([...added, { source: 'modrinth', name: hit.title, modrinth: {
                            projectId: hit.project_id, versionId: selected.id, version: selected.version_number,
                          } }]);
                          setProject(undefined);
                        }}>Select</button>
                      </>}
                  </div>
                ) : (
                  <button type="button" disabled={chosen} onClick={() => { setProject(hit); setVersion(''); }}>
                    {chosen ? 'Selected' : 'Versions'}
                  </button>
                )}
              </li>
            );
          })}
        </ul>}
    </>
  );
}
