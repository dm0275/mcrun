import { Dispatch, FormEvent, ReactNode, SetStateAction, useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import JSZip from 'jszip';
import {
  addServerMount,
  createServer,
  deleteServer,
  discardPrismImport,
  listServers,
  ModSpec,
  ServerInfo,
  ServerMetadata,
  ServerType,
  updateServer,
  startServer,
  stopServer,
  sendRconCommand,
  uploadPrismZip,
} from './api';
import './App.css';

interface CreateFormState {
  worldName: string;
  type: ServerType;
  version: string;
  maxMemory: string;
  port: string;
  seed: string;
  mods: string;
  enableRcon: boolean;
  rconPort: string;
  rconPassword: string;
}

interface UpdateServerInput {
  worldName: string;
  maxMemory?: string;
  minMemory?: string;
  mods?: ModInput[];
  disabledPrismMods?: string[];
  enableRcon?: boolean;
  rconPort?: string;
  rconPassword?: string;
}

interface EditFormState {
  maxMemory: string;
  mods: ModInput[];
  disabledPrismMods: Set<string>;
  newMod: ModDraft;
  addError: string | null;
  enableRcon: boolean;
  rconPort: string;
  rconPassword: string;
}

interface ModInput {
  projectId: number;
  fileId?: number;
  version?: string;
  name?: string;
}

interface ModDraft {
  projectId: string;
  fileId: string;
  version: string;
}

const initialCreateState: CreateFormState = {
  worldName: '',
  type: 'vanilla',
  version: '',
  maxMemory: '3G',
  port: '',
  seed: '',
  mods: '',
  enableRcon: true,
  rconPort: '',
  rconPassword: 'minecraft',
};

const compareModNames = new Intl.Collator(undefined, { sensitivity: 'base', numeric: true }).compare;

function togglePrismSelection(previous: Set<string>, item: string, checked: boolean) {
  const selected = new Set(previous);
  if (checked) {
    selected.add(item);
  } else {
    selected.delete(item);
  }
  return selected;
}

export default function App() {
  const [createForm, setCreateForm] = useState<CreateFormState>(initialCreateState);
  const queryClient = useQueryClient();
  const [manifestError, setManifestError] = useState<string | null>(null);
  const [selectedServer, setSelectedServer] = useState<ServerInfo | null>(null);
  const [prismMods, setPrismMods] = useState<Set<string>>(new Set());
  const [prismMountDirs, setPrismMountDirs] = useState<Set<string>>(new Set());
  const [folderFilter, setFolderFilter] = useState('');
  const prismUpload = useMutation({
    mutationFn: uploadPrismZip,
    onSuccess: (preview, file) => {
      setPrismMods(new Set(preview.mods));
      setPrismMountDirs(new Set(preview.defaultMountDirs ?? []));
      setFolderFilter('');
      setCreateForm((prev) => ({
        ...prev,
        worldName: prev.worldName || slugifyWorldName(file.name.replace(/\.zip$/i, '')),
      }));
    },
  });
  const prism = prismUpload.data;
  const visibleMountDirs = prism?.mountDirs.filter((dir) => dir.toLowerCase().includes(folderFilter.trim().toLowerCase())) ?? [];

  const createMutation = useMutation({
    mutationFn: () =>
      createServer({
        worldName: createForm.worldName.trim(),
        type: prism ? 'forge' : createForm.type,
        version: prism ? `forge-${prism.minecraftVersion}` : createForm.version.trim() || undefined,
        maxMemory: createForm.maxMemory.trim() || undefined,
        minMemory: createForm.maxMemory.trim() || undefined,
        port: createForm.port.trim() || undefined,
        seed: createForm.seed.trim() || undefined,
        curseForgeMods: parseModsInput(createForm.mods),
        prismImportId: prism?.id,
        prismMods: prism ? Array.from(prismMods) : undefined,
        prismMountDirs: prism ? Array.from(prismMountDirs) : undefined,
        enableRcon: createForm.enableRcon,
        rconPort: createForm.enableRcon ? createForm.rconPort.trim() || undefined : undefined,
        rconPassword: createForm.rconPassword.trim() || undefined,
      }),
    onSettled: () => {
      queryClient.invalidateQueries({ queryKey: ['servers'] });
    },
  });

  const startMutation = useMutation({
    mutationFn: (worldName: string) => startServer(worldName.trim()),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['servers'] });
    },
  });

  const stopMutation = useMutation({
    mutationFn: (worldName: string) => stopServer(worldName.trim()),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['servers'] });
    },
  });

  const deleteMutation = useMutation({
    mutationFn: (worldName: string) => deleteServer(worldName.trim()),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['servers'] });
    },
  });

  const updateMutation = useMutation({
    mutationFn: (payload: UpdateServerInput) =>
      updateServer({
        worldName: payload.worldName,
        maxMemory: payload.maxMemory,
        minMemory: payload.minMemory ?? payload.maxMemory,
        curseForgeMods: payload.mods?.map(formatModInput),
        disabledPrismMods: payload.disabledPrismMods,
        enableRcon: payload.enableRcon,
        rconPort: payload.rconPort,
        rconPassword: payload.rconPassword,
      }),
    onSuccess: () => {
      // Invalidate queries - refetch will happen in onUpdate handler
      queryClient.invalidateQueries({ queryKey: ['servers'] });
    },
  });

  const restartMutation = useMutation({
    mutationFn: async (payload: { worldName: string; status?: string }) => {
      const name = payload.worldName.trim();
      if (!name) {
        throw new Error('World name is required to restart');
      }

      if (payload.status === 'running') {
        await stopServer(name);
      }
      await startServer(name);
      return { worldName: name };
    },
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['servers'] });
    },
  });

  const serversQuery = useQuery({
    queryKey: ['servers'],
    queryFn: listServers,
  });

  const findRunningPortConflict = (port: string, excludeWorld: string) =>
    serversQuery.data?.find(
      (server) => server.status === 'running' && server.worldName !== excludeWorld &&
        (server.metadata?.port === port || (server.metadata?.enableRcon && server.metadata.rconPort === port)),
    );

  const onSubmitCreate = (event: FormEvent) => {
    event.preventDefault();
    if (!createForm.worldName.trim() || prismUpload.isPending) {
      return;
    }
    createMutation.mutate(undefined, {
      onSuccess: () => {
        setCreateForm(initialCreateState);
        prismUpload.reset();
        setPrismMods(new Set());
        setPrismMountDirs(new Set());
      },
    });
  };

  return (
    <main className="app-shell">
      <header className="app-header">
        <div className="header-content">
          <h1 className="app-title">
            <span className="title-icon">⚙️</span>
            MCRUN
          </h1>
          <p className="header-description">Manage your Minecraft servers with ease</p>
        </div>
      </header>

      <section>
        <h2 className="section-title">
          <span className="section-icon">➕</span>
          Create New Server
        </h2>
        <form className="card create-form" onSubmit={onSubmitCreate}>
          <label>
            Import CurseForge manifest (.json or .zip)
            <input
              type="file"
              accept="application/json,.json,application/zip,.zip"
              disabled={prismUpload.isPending || Boolean(prism) || createMutation.isPending}
              onChange={(e) => {
                const file = e.target.files?.[0];
                if (!file) {
                  return;
                }
                parseManifestFile(file, setCreateForm, setManifestError);
              }}
            />
            <small className="helper-text">
              Prefills world, server type, and mods using a CurseForge modpack manifest.
            </small>
          </label>
          {manifestError && <p className="error">{manifestError}</p>}

          <label>
            Import Prism Launcher ZIP
            <input
              type="file"
              accept=".zip,application/zip"
              disabled={prismUpload.isPending || Boolean(prism) || createMutation.isPending}
              onChange={(event) => {
                const file = event.currentTarget.files?.[0];
                event.currentTarget.value = '';
                if (file) {
                  setManifestError(null);
                  prismUpload.mutate(file);
                }
              }}
            />
            <small className="helper-text">Choose a native Prism export with its mods folder included.</small>
          </label>
          {prismUpload.isPending && <p className="muted" role="status">Uploading and inspecting Prism ZIP…</p>}
          {prismUpload.isError && <p className="error" role="alert">{prismUpload.error.message}</p>}
          {prism && (
            <div className="mod-list-card">
              <div className="mod-list-header">
                <div>
                  <p className="mod-list-title">Minecraft {prism.minecraftVersion} · Forge {prism.forgeVersion}</p>
                  <p className="muted">{prismMods.size} of {prism.mods.length} bundled mods selected</p>
                </div>
                <button
                  type="button"
                  className="btn-secondary"
                  disabled={createMutation.isPending}
                  onClick={() => {
                    void discardPrismImport(prism.id).catch(() => {});
                    prismUpload.reset();
                    setPrismMods(new Set());
                    setPrismMountDirs(new Set());
                    createMutation.reset();
                  }}
                >
                  Remove ZIP
                </button>
              </div>
              {prism.imageForgeVersion && prism.imageForgeVersion !== prism.forgeVersion && (
                <p className="info" role="status">
                  The server image uses Forge {prism.imageForgeVersion}. Mods that require Forge {prism.forgeVersion} may fail to load.
                </p>
              )}
              <p className="muted">Deselect any mods that are only needed on the Minecraft client.</p>
              <div className="mod-list prism-checklist" role="group" aria-label="Bundled mods">
                {[...prism.mods].sort(compareModNames).map((mod) => (
                  <label className="checkbox-row" key={mod}>
                    <input
                      type="checkbox"
                      checked={prismMods.has(mod)}
                      disabled={createMutation.isPending}
                      onChange={(event) => {
                        const checked = event.currentTarget.checked;
                        setPrismMods((previous) => togglePrismSelection(previous, mod, checked));
                      }}
                    />
                    <span>{mod}</span>
                  </label>
                ))}
              </div>
              {prism.mountDirs.length > 0 && (
                <div className="mod-list-card" role="group" aria-label="Folders to mount">
                  <p className="mod-list-title">Folders to mount</p>
                  <p className="muted">Select top-level folders to copy and mount with their contents.</p>
                  <input
                    type="search"
                    aria-label="Filter folders"
                    placeholder="Filter folders"
                    value={folderFilter}
                    onChange={(event) => setFolderFilter(event.target.value)}
                  />
                  <div className="mod-list prism-checklist">
                    {visibleMountDirs.map((dir) => (
                      <label className="checkbox-row" key={dir}>
                        <input
                          type="checkbox"
                          checked={prismMountDirs.has(dir)}
                          disabled={createMutation.isPending}
                          onChange={(event) => {
                            const checked = event.currentTarget.checked;
                            setPrismMountDirs((previous) => togglePrismSelection(previous, dir, checked));
                          }}
                        />
                        <span>{dir}/</span>
                      </label>
                    ))}
                    {visibleMountDirs.length === 0 && <p className="muted">No matching folders.</p>}
                  </div>
                </div>
              )}
            </div>
          )}

          <label>
            World name
            <input
              type="text"
              value={createForm.worldName}
              onChange={(e) => setCreateForm({ ...createForm, worldName: e.target.value })}
              required
              placeholder="my-awesome-world"
            />
          </label>

          <label>
            Server type
            <select
              value={prism ? 'forge' : createForm.type}
              disabled={Boolean(prism)}
              onChange={(e) =>
                setCreateForm({ ...createForm, type: e.target.value as ServerType })
              }
            >
              <option value="vanilla">Vanilla</option>
              <option value="forge">Forge</option>
              <option value="fabric">Fabric</option>
            </select>
          </label>

          <label>
            Version (optional)
            <input
              type="text"
              value={prism ? `forge-${prism.minecraftVersion}` : createForm.version}
              readOnly={Boolean(prism)}
              onChange={(e) => setCreateForm({ ...createForm, version: e.target.value })}
              placeholder="forge-1.20.1"
            />
          </label>

          <label>
            Max memory
            <input
              type="text"
              value={createForm.maxMemory}
              onChange={(e) => setCreateForm({ ...createForm, maxMemory: e.target.value })}
              placeholder="3G"
            />
          </label>

          <label>
            Seed (optional)
            <input
              type="text"
              value={createForm.seed}
              onChange={(e) => setCreateForm({ ...createForm, seed: e.target.value })}
              placeholder="Leave blank for random"
            />
          </label>

          <label>
            Game port
            <input
              type="text"
              inputMode="numeric"
              value={createForm.port}
              onChange={(e) => setCreateForm({ ...createForm, port: e.target.value })}
              placeholder="Auto"
            />
          </label>

          <div className="inline-fields">
            <label className="checkbox-row">
              <input
                type="checkbox"
                checked={createForm.enableRcon}
                onChange={(e) => setCreateForm({ ...createForm, enableRcon: e.target.checked })}
              />
              Enable RCON
            </label>
            <label>
              RCON port
              <input
                type="text"
                inputMode="numeric"
                value={createForm.rconPort}
                onChange={(e) => setCreateForm({ ...createForm, rconPort: e.target.value })}
                placeholder="Auto"
                disabled={!createForm.enableRcon}
              />
            </label>
            <label>
              RCON password
              <input
                type="password"
                value={createForm.rconPassword}
                onChange={(e) => setCreateForm({ ...createForm, rconPassword: e.target.value })}
                placeholder="minecraft"
                disabled={!createForm.enableRcon}
              />
            </label>
          </div>

          <label>
            CurseForge mods (comma separated `projectId:fileId`)
            <textarea
              rows={3}
              value={createForm.mods}
              onChange={(e) => setCreateForm({ ...createForm, mods: e.target.value })}
              placeholder="238222:6570130"
            />
          </label>

          <button type="submit" className="btn-primary" disabled={createMutation.isPending || prismUpload.isPending}>
            {createMutation.isPending ? (
              <>
                <span className="spinner-small"></span>
                Creating server…
              </>
            ) : (
              <>
                <span>🚀</span>
                Create server
              </>
            )}
          </button>

          {createMutation.isError && (
            <p className="error">{createMutation.error.message}</p>
          )}
          {createMutation.data?.warning && <p className="error" role="status">{createMutation.data.warning}</p>}
          {createMutation.isSuccess && !createMutation.data.warning && (
            <p className="success">
              Server {createMutation.data.worldName} is {createMutation.data.status}
            </p>
          )}
        </form>
      </section>

      <section>
        <div className="servers-header">
          <h2 className="section-title">
            <span className="section-icon">🖥️</span>
            Server Dashboard
          </h2>
          <button
            type="button"
            className="btn-refresh"
            disabled={serversQuery.isRefetching}
            onClick={() => serversQuery.refetch()}
            title="Refresh server list"
          >
            {serversQuery.isRefetching ? (
              <>
                <span className="spinner-small"></span>
                Refreshing…
              </>
            ) : (
              <>
                <span>🔄</span>
                Refresh
              </>
            )}
          </button>
        </div>
        <div className="card">
          {serversQuery.isLoading && (
            <div className="empty-state">
              <span className="empty-icon">⏳</span>
              <p className="info">Loading servers…</p>
            </div>
          )}
          {serversQuery.isError && (
            <div className="empty-state">
              <span className="empty-icon">❌</span>
              <p className="error">{(serversQuery.error as Error).message}</p>
            </div>
          )}
          {serversQuery.isSuccess && serversQuery.data.length === 0 && (
            <div className="empty-state">
              <span className="empty-icon">📦</span>
              <p className="info">No servers found. Create your first server to get started!</p>
            </div>
          )}
          {serversQuery.isSuccess && serversQuery.data.length > 0 && (
            <div className="server-table">
              <div className="server-table__header">
                <span>World</span>
                <span>Type</span>
                <span>Version</span>
                <span>Port</span>
                <span>Mods</span>
                <span>Status</span>
                <span>Compose</span>
                <span>Actions</span>
              </div>
              {serversQuery.data.map((server) => (
                <ServerRow
                  key={server.worldName}
                  server={server}
                  onSelect={() => setSelectedServer(server)}
                  onStart={() => startMutation.mutate(server.worldName)}
                  onStop={() => stopMutation.mutate(server.worldName)}
                  onDelete={() => deleteMutation.mutate(server.worldName)}
                  onUpdate={async (payload, options) => {
                    await updateMutation.mutateAsync(payload);
                    // Wait for query refetch to complete to ensure fresh data
                    await queryClient.refetchQueries({ queryKey: ['servers'] });
                    options?.onSuccess?.();
                  }}
                  onRestart={(payload) => restartMutation.mutate(payload)}
                  queryClient={queryClient}
                  startBusy={
                    startMutation.isPending && startMutation.variables === server.worldName
                  }
                  stopBusy={stopMutation.isPending && stopMutation.variables === server.worldName}
                  deleteBusy={
                    deleteMutation.isPending && deleteMutation.variables === server.worldName
                  }
                  portConflict={
                    server.metadata?.port
                      ? findRunningPortConflict(server.metadata.port, server.worldName)
                      : undefined
                  }
                  rconConflict={
                    server.metadata?.rconPort && server.metadata.enableRcon
                      ? findRunningPortConflict(server.metadata.rconPort, server.worldName)
                      : undefined
                  }
                  updateBusy={
                    updateMutation.isPending &&
                    updateMutation.variables?.worldName === server.worldName
                  }
                  updateError={
                    updateMutation.isError &&
                    updateMutation.variables?.worldName === server.worldName
                      ? updateMutation.error instanceof Error
                        ? updateMutation.error.message
                        : 'Failed to update server'
                      : null
                  }
                  restartBusy={
                    restartMutation.isPending &&
                    restartMutation.variables?.worldName === server.worldName
                  }
                  restartError={
                    restartMutation.isError &&
                    restartMutation.variables?.worldName === server.worldName
                      ? restartMutation.error instanceof Error
                        ? restartMutation.error.message
                        : 'Failed to restart server'
                      : null
                  }
                  restartSuccess={
                    restartMutation.isSuccess &&
                    restartMutation.variables?.worldName === server.worldName
                  }
                  resetRestart={restartMutation.reset}
                  resetUpdate={updateMutation.reset}
                />
              ))}
            </div>
          )}
        </div>
      </section>
      {selectedServer && (
        <ServerDetailModal
          server={selectedServer}
          onClose={() => setSelectedServer(null)}
        />
      )}
    </main>
  );
}

interface ServerRowProps {
  server: ServerInfo;
  onSelect: () => void;
  onStart: () => void;
  onStop: () => void;
  onDelete: () => void;
  onUpdate: (payload: UpdateServerInput, options?: { onSuccess?: () => void }) => void | Promise<void>;
  onRestart: (payload: { worldName: string; status?: string }) => void;
  queryClient: ReturnType<typeof useQueryClient>;
  startBusy: boolean;
  stopBusy: boolean;
  deleteBusy: boolean;
  updateBusy: boolean;
  updateError: string | null;
  restartBusy: boolean;
  restartError: string | null;
  restartSuccess: boolean;
  resetRestart: () => void;
  resetUpdate: () => void;
  portConflict?: ServerInfo;
  rconConflict?: ServerInfo;
}

function ServerRow({
  server,
  onSelect,
  onStart,
  onStop,
  onDelete,
  onUpdate,
  onRestart,
  queryClient,
  startBusy,
  stopBusy,
  deleteBusy,
  updateBusy,
  updateError,
  restartBusy,
  restartError,
  restartSuccess,
  resetRestart,
  resetUpdate,
  portConflict,
  rconConflict,
}: ServerRowProps) {
  const meta: ServerMetadata | undefined = server.metadata;
  const [isEditing, setIsEditing] = useState(false);
  const [pendingRestart, setPendingRestart] = useState(false);
  const [confirmDeleteOpen, setConfirmDeleteOpen] = useState(false);
  const [deleteInitiated, setDeleteInitiated] = useState(false);
  const [editForm, setEditForm] = useState<EditFormState>(() => buildEditFormState(meta));
  const [mountPath, setMountPath] = useState('');
  const mountArchive = useRef<HTMLInputElement>(null);
  const mountMutation = useMutation({
    mutationFn: () => addServerMount(server.worldName, mountPath.trim(), mountArchive.current?.files?.[0]),
    onSuccess: (metadata) => {
      queryClient.setQueryData<ServerInfo[]>(['servers'], (servers) =>
        servers?.map((item) => item.worldName === server.worldName ? { ...item, metadata } : item),
      );
      setMountPath('');
      if (mountArchive.current) mountArchive.current.value = '';
      setPendingRestart(true);
    },
  });
  const editBusy = updateBusy || restartBusy || mountMutation.isPending;
  const modsDisplay = formatMods(meta?.mods, activePrismMods(meta));
  const sortedManagedMods = editForm.mods
    .map((mod, index) => ({ mod, index }))
    .sort((a, b) => compareModNames(modInputName(a.mod), modInputName(b.mod)));

  const statusClass = server.status === 'running' ? 'status-running' : server.status === 'stopped' ? 'status-stopped' : 'status-unknown';
  const typeClass = meta?.type ? `type-badge type-${meta.type}` : 'type-badge';

  const startDisabled = startBusy || Boolean(portConflict || rconConflict);
  const startTitle = portConflict
    ? `Port ${meta?.port ?? '25565'} used by ${portConflict.worldName}`
    : rconConflict
      ? `RCON port ${meta?.rconPort ?? '25575'} used by ${rconConflict.worldName}`
      : 'Start server';

  // Close modal when restart succeeds
  useEffect(() => {
    if (pendingRestart && restartSuccess && !restartBusy) {
      setIsEditing(false);
      setPendingRestart(false);
    }
  }, [pendingRestart, restartBusy, restartSuccess]);

  useEffect(() => {
    if (deleteInitiated && !deleteBusy) {
      setConfirmDeleteOpen(false);
      setDeleteInitiated(false);
    }
  }, [deleteInitiated, deleteBusy]);

  useEffect(() => {
    if (deleteInitiated && !deleteBusy) {
      setConfirmDeleteOpen(false);
      setDeleteInitiated(false);
    }
  }, [deleteInitiated, deleteBusy]);

  const handleOpenEdit = () => {
    resetUpdate();
    resetRestart();
    setPendingRestart(false);
    setMountPath('');
    mountMutation.reset();
    setEditForm(buildEditFormState(meta));
    setIsEditing(true);
  };

  const handleCloseEdit = () => {
    if (editBusy) return;
    resetUpdate();
    setPendingRestart(false);
    setIsEditing(false);
    setEditForm(buildEditFormState(meta));
  };

  const handleRemoveMod = (index: number) => {
    setEditForm((prev) => ({
      ...prev,
      mods: prev.mods.filter((_, i) => i !== index),
    }));
  };

  const handleAddMod = () => {
    const projectId = Number(editForm.newMod.projectId.trim());
    const fileIdStr = editForm.newMod.fileId.trim();
    const version = editForm.newMod.version.trim();

    if (!Number.isInteger(projectId) || projectId <= 0) {
      setEditForm((prev) => ({ ...prev, addError: 'Project ID must be a positive number' }));
      return;
    }

    if (!fileIdStr) {
      setEditForm((prev) => ({ ...prev, addError: 'File ID is required' }));
      return;
    }

    const parsedFileId = Number(fileIdStr);
    if (!Number.isInteger(parsedFileId) || parsedFileId <= 0) {
      setEditForm((prev) => ({ ...prev, addError: 'File ID must be a positive number' }));
      return;
    }
    const fileId = parsedFileId;

    const duplicate = editForm.mods.find(
      (mod) => mod.projectId === projectId && mod.fileId === fileId,
    );
    if (duplicate) {
      setEditForm((prev) => ({ ...prev, addError: 'Mod already added' }));
      return;
    }

    const newMod: ModInput = {
      projectId,
      fileId,
      version: version || undefined,
    };

    setEditForm((prev) => ({
      ...prev,
      mods: [...prev.mods, newMod],
      newMod: { projectId: '', fileId: '', version: '' },
      addError: null,
    }));
  };

  const handleUpdateSubmit = async (event: FormEvent) => {
    event.preventDefault();
    if (editBusy) return;
    const normalizedMax = editForm.maxMemory.trim();
    const modsList = editForm.mods;
    const modsChanged = modsList.map(formatModInput).join(',') !==
      modsFromMetadata(meta?.mods).map(formatModInput).join(',');
    const disabledPrismMods = Array.from(editForm.disabledPrismMods);
    const originalDisabled = new Set(meta?.disabledPrismMods);
    const prismModsChanged = disabledPrismMods.length !== originalDisabled.size ||
      disabledPrismMods.some((name) => !originalDisabled.has(name));

    try {
      await onUpdate(
        {
          worldName: server.worldName,
          maxMemory: normalizedMax || undefined,
          minMemory: normalizedMax || undefined,
          mods: modsChanged ? modsList : undefined,
          disabledPrismMods: prismModsChanged ? disabledPrismMods : undefined,
          enableRcon: editForm.enableRcon,
          rconPort: editForm.enableRcon ? editForm.rconPort.trim() || 'auto' : undefined,
          rconPassword: editForm.enableRcon ? editForm.rconPassword.trim() || undefined : undefined,
        },
        {
          onSuccess: () => {
            // Update completed and query refetched, now safe to show restart prompt
            setPendingRestart(true);
          },
        },
      );
    } catch (error) {
      // The update error is displayed by the form.
    }
  };

  const handleRestart = async () => {
    resetRestart();
    // Refetch to get the absolute latest server data before restarting
    // This ensures we have the most up-to-date status and configuration
    await queryClient.refetchQueries({ queryKey: ['servers'] });
    
    // Get the latest server data from the cache
    const servers = queryClient.getQueryData<ServerInfo[]>(['servers']);
    const latestServer = servers?.find((s) => s.worldName === server.worldName);
    
    // Use the latest server status, or fall back to current prop, or default to 'stopped'
    const currentStatus = latestServer?.status || server.status || 'stopped';
    onRestart({ worldName: server.worldName, status: currentStatus });
  };

  return (
    <>
      <div
        className="server-table__row server-table__row--clickable"
        onClick={onSelect}
        onKeyDown={(e) => {
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault();
            onSelect();
          }
        }}
        role="button"
        tabIndex={0}
      >
        <span>
          <strong className="world-name">{server.worldName}</strong>
        </span>
        <span><span className={typeClass}>{meta?.type ?? '—'}</span></span>
        <span className="version">{meta?.version ?? '—'}</span>
        <span className="port">{meta?.port ?? '25565'}</span>
        <span className="mods" title={modsDisplay.title || undefined}>{modsDisplay.display}</span>
        <span><span className={`status-badge ${statusClass}`}>{server.status ?? 'unknown'}</span></span>
        <span>{server.hasCompose ? <span className="compose-badge">✓</span> : '—'}</span>
        <span className="action-buttons">
          <button
            type="button"
            className="icon-button play"
            onClick={(e) => {
              e.stopPropagation();
              onStart();
            }}
            disabled={startDisabled}
            title={startTitle}
          >
            {startBusy ? SpinnerIcon : PlayIcon}
        </button>
        <button
          type="button"
          className="icon-button"
          onClick={(e) => {
            e.stopPropagation();
            onStop();
          }}
            disabled={stopBusy}
            title="Stop server"
        >
          {stopBusy ? SpinnerIcon : StopIcon}
        </button>
        <button
          type="button"
          className="icon-button"
          onClick={(e) => {
            e.stopPropagation();
            handleOpenEdit();
          }}
          disabled={updateBusy}
          title="Edit server config"
        >
          {updateBusy ? SpinnerIcon : EditIcon}
        </button>
        <button
          type="button"
          className="icon-button danger"
          onClick={(e) => {
            e.stopPropagation();
            setConfirmDeleteOpen(true);
          }}
          disabled={deleteBusy}
          title="Delete server"
        >
          {deleteBusy ? SpinnerIcon : TrashIcon}
        </button>
      </span>
    </div>
      {isEditing && (
        <Modal onClose={restartBusy ? () => {} : handleCloseEdit} ariaLabel={`Edit server ${server.worldName}`}>
          <div className="modal-header">
            <div>
              <p className="modal-eyebrow">Editing server</p>
              <h3 className="modal-title">{server.worldName}</h3>
            </div>
            <button
              type="button"
              className="icon-button"
              onClick={handleCloseEdit}
              disabled={editBusy}
              aria-label="Close"
            >
              {CloseIcon}
            </button>
          </div>
          <form className="server-edit-form" onSubmit={handleUpdateSubmit}>
            <div className="server-edit-grid">
              <label>
                Max memory
                <input
                  type="text"
                  value={editForm.maxMemory}
                  onChange={(e) => setEditForm({ ...editForm, maxMemory: e.target.value })}
                  placeholder="3G"
                />
              </label>
              {meta && server.hasCompose && (
                <div className="mod-list-card">
                  <p className="mod-list-title">Mounted folders</p>
                  {Boolean(meta.mountDirs?.length) && (
                    <ul className="mod-list">
                      {meta.mountDirs?.map((dir) => <li key={dir}>{dir}/</li>)}
                    </ul>
                  )}
                  <label>
                    Folder path
                    <input
                      type="text"
                      value={mountPath}
                      onChange={(event) => setMountPath(event.target.value)}
                      placeholder="e.g. packs/server"
                      disabled={editBusy}
                    />
                  </label>
                  <label>
                    Folder ZIP (optional)
                    <input ref={mountArchive} type="file" accept=".zip,application/zip" disabled={editBusy} />
                  </label>
                  <button
                    type="button"
                    className="btn-secondary"
                    disabled={editBusy || !mountPath.trim()}
                    onClick={() => {
                      resetRestart();
                      mountMutation.mutate();
                    }}
                  >
                    {mountMutation.isPending ? 'Adding folder…' : 'Add folder'}
                  </button>
                  {mountMutation.error && <p className="error" role="alert">{mountMutation.error.message}</p>}
                </div>
              )}
              {Boolean(meta?.importedMods?.length) && (
                <div className="mod-list-card">
                  <div>
                    <p className="mod-list-title">Bundled Prism mods</p>
                    <p className="muted">Uncheck a JAR to disable it for the next server start.</p>
                  </div>
                  <div className="mod-list prism-checklist" role="group" aria-label="Bundled Prism mods">
                    {[...(meta?.importedMods ?? [])].sort(compareModNames).map((mod) => (
                      <label className="checkbox-row" key={mod}>
                        <input
                          type="checkbox"
                          checked={!editForm.disabledPrismMods.has(mod)}
                          disabled={updateBusy || restartBusy}
                          onChange={(event) => {
                            const disabled = !event.currentTarget.checked;
                            setEditForm((prev) => ({
                              ...prev,
                              disabledPrismMods: togglePrismSelection(prev.disabledPrismMods, mod, disabled),
                            }));
                          }}
                        />
                        <span>{mod}</span>
                      </label>
                    ))}
                  </div>
                </div>
              )}
              <div className="mod-list-card">
                <div className="mod-list-header">
                  <div>
                    <p className="mod-list-title">RCON</p>
                    <p className="muted">Control RCON access for this server.</p>
                  </div>
                </div>
                <div className="mod-add-row">
                  <label className="checkbox-row">
                    <input
                      type="checkbox"
                      checked={editForm.enableRcon}
                      onChange={(e) => setEditForm((prev) => ({ ...prev, enableRcon: e.target.checked }))}
                    />
                    Enable RCON
                  </label>
                  <label>
                    RCON port
                    <input
                      type="text"
                      inputMode="numeric"
                      value={editForm.rconPort}
                      onChange={(e) => setEditForm((prev) => ({ ...prev, rconPort: e.target.value }))}
                      placeholder="Auto"
                      disabled={!editForm.enableRcon}
                    />
                  </label>
                  <label>
                    RCON password
                    <input
                      type="password"
                      value={editForm.rconPassword}
                      onChange={(e) => setEditForm((prev) => ({ ...prev, rconPassword: e.target.value }))}
                      placeholder="minecraft"
                      disabled={!editForm.enableRcon}
                    />
                  </label>
                </div>
              </div>
              <div className="mod-list-card">
                <div className="mod-list-header">
                  <div>
                    <p className="mod-list-title">CurseForge mods</p>
                    <p className="muted">Add by project ID, file ID and optional version.</p>
                  </div>
                  <span className="pill">{editForm.mods.length} mods</span>
                </div>
                <div className="mod-list">
                  {editForm.mods.length === 0 ? (
                    <p className="muted">No mods added yet.</p>
                  ) : (
                    sortedManagedMods.map(({ mod, index }) => (
                      <div className="mod-row" key={`${mod.projectId}-${mod.fileId ?? 'latest'}-${index}`}>
                        <div className="mod-info">
                          <div className="mod-name">{modInputName(mod)}</div>
                          <div className="mod-meta">
                            Project {mod.projectId}
                            {mod.fileId ? ` · File ${mod.fileId}` : ' · Latest file'}
                            {mod.version ? ` · ${mod.version}` : ''}
                          </div>
                        </div>
                        <button
                          type="button"
                          className="icon-button danger"
                          onClick={() => handleRemoveMod(index)}
                          title="Remove mod"
                        >
                          {TrashIcon}
                        </button>
                      </div>
                    ))
                  )}
                </div>
                <div className="mod-add-row">
                  <label>
                    Project ID
                    <input
                      type="text"
                      inputMode="numeric"
                      value={editForm.newMod.projectId}
                      onChange={(e) =>
                        setEditForm((prev) => ({
                          ...prev,
                          newMod: { ...prev.newMod, projectId: e.target.value },
                          addError: null,
                        }))
                      }
                      placeholder="e.g. 238222"
                    />
                  </label>
                  <label>
                    File ID
                    <input
                      type="text"
                      inputMode="numeric"
                      value={editForm.newMod.fileId}
                      onChange={(e) =>
                        setEditForm((prev) => ({
                          ...prev,
                          newMod: { ...prev.newMod, fileId: e.target.value },
                          addError: null,
                        }))
                      }
                      placeholder="e.g. 6570130"
                    />
                  </label>
                  <label>
                    Version (optional)
                    <input
                      type="text"
                      value={editForm.newMod.version}
                      onChange={(e) =>
                        setEditForm((prev) => ({
                          ...prev,
                          newMod: { ...prev.newMod, version: e.target.value },
                          addError: null,
                        }))
                      }
                      placeholder="e.g. 1.20.1"
                    />
                  </label>
                  <button type="button" className="btn-secondary add-mod-button" onClick={handleAddMod}>
                    Add mod
                  </button>
                </div>
                {editForm.addError && <p className="error">{editForm.addError}</p>}
              </div>
            </div>
            {updateError && <p className="error">{updateError}</p>}
            <div className="server-edit-actions">
              <button type="submit" className="btn-primary" disabled={editBusy}>
                {updateBusy ? (
                  <>
                    <span className="spinner-small"></span>
                    Saving…
                  </>
                ) : (
                  <>
                    <span>💾</span>
                    Save changes
                  </>
                )}
              </button>
              <button
                type="button"
                className="btn-secondary"
                onClick={handleCloseEdit}
                disabled={editBusy}
              >
                Cancel
              </button>
            </div>
            {pendingRestart && (
                <div className="inline-warning">
                  <div>
                    {restartBusy ? (
                      <>
                        <span className="spinner-small"></span>
                        <strong>Restarting…</strong> Applying changes and restarting now.
                      </>
                    ) : (
                      <>
                        <strong>Restart required.</strong> Changes apply after restarting this server.
                      </>
                    )}
                  </div>
                <div className="inline-warning__actions">
                  <button
                    type="button"
                    className="btn-primary"
                    onClick={handleRestart}
                    disabled={editBusy}
                  >
                    {restartBusy ? (
                      <>
                        <span className="spinner-small"></span>
                        Restarting…
                      </>
                    ) : (
                      <>
                        <span>🔄</span>
                        Restart now
                      </>
                    )}
                  </button>
                  <button
                    type="button"
                    className="btn-secondary"
                    onClick={() => setPendingRestart(false)}
                    disabled={restartBusy}
                  >
                    Later
                  </button>
                </div>
                {restartError && <p className="error">{restartError}</p>}
              </div>
            )}
          </form>
        </Modal>
      )}
      {confirmDeleteOpen && (
        <Modal onClose={() => (!deleteBusy ? setConfirmDeleteOpen(false) : undefined)} ariaLabel={`Delete server ${server.worldName}`}>
          <div className="modal-header">
            <div>
              <p className="modal-eyebrow">Delete server</p>
              <h3 className="modal-title">{server.worldName}</h3>
            </div>
            <button
              type="button"
              className="icon-button"
              onClick={() => setConfirmDeleteOpen(false)}
              disabled={deleteBusy}
              aria-label="Close"
            >
              {CloseIcon}
            </button>
          </div>
          <div className="modal-body">
            <p className="muted">
              This action is irreversible. All data for this server will be permanently removed.
            </p>
          </div>
          <div className="server-edit-actions">
            <button
              type="button"
              className="btn-secondary"
              onClick={() => setConfirmDeleteOpen(false)}
              disabled={deleteBusy}
            >
              Cancel
            </button>
            <button
              type="button"
              className="btn-primary danger-button"
              onClick={() => {
                setDeleteInitiated(true);
                onDelete();
              }}
              disabled={deleteBusy}
            >
              {deleteBusy ? (
                <>
                  <span className="spinner-small"></span>
                  Deleting…
                </>
              ) : (
                <>
                  <span>🗑️</span>
                  Delete forever
                </>
              )}
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}

function parseManifestFile(
  file: File,
  updateForm: Dispatch<SetStateAction<CreateFormState>>,
  setError: (message: string | null) => void,
) {
  setError(null);
  readManifestContent(file)
    .then((content) => {
      let manifest: any;
      try {
        manifest = JSON.parse(content);
      } catch (err) {
        throw new Error('Invalid JSON manifest file');
      }

      const name = typeof manifest?.name === 'string' ? manifest.name : '';
      const minecraftVersion =
        typeof manifest?.minecraft?.version === 'string' ? manifest.minecraft.version : '';
      const loaderId =
        manifest?.minecraft?.modLoaders?.find((l: any) => l?.primary)?.id ??
        manifest?.minecraft?.modLoaders?.[0]?.id ??
        '';

      const inferredType: ServerType = inferServerType(loaderId);
      const normalizedWorld = slugifyWorldName(name);
      const manifestMods = Array.isArray(manifest?.files)
        ? manifest.files
            .map((entry: any) => {
              const projectId = entry?.projectID ?? entry?.projectId;
              const fileId = entry?.fileID ?? entry?.fileId;
              if (!projectId) {
                return null;
              }
              const versionPart = minecraftVersion ? `@${minecraftVersion}` : '';
              const filePart = fileId ? `:${fileId}` : '';
              return `${projectId}${filePart}${versionPart}`;
            })
            .filter(Boolean)
        : [];

      updateForm((prev) => ({
        ...prev,
        worldName: normalizedWorld || prev.worldName,
        type: inferredType ?? prev.type,
        version:
          minecraftVersion && inferredType !== 'vanilla'
            ? `${inferredType}-${minecraftVersion}`
            : prev.version || minecraftVersion,
        mods: manifestMods.length > 0 ? Array.from(new Set(manifestMods)).join(', ') : prev.mods,
      }));
    })
    .catch((err: unknown) => {
      setError(err instanceof Error ? err.message : 'Failed to parse manifest file');
    });
}

async function readManifestContent(file: File): Promise<string> {
  const lowerName = file.name.toLowerCase();
  const isZip =
    lowerName.endsWith('.zip') ||
    file.type === 'application/zip' ||
    file.type === 'application/x-zip-compressed';

  if (!isZip) {
    return file.text();
  }

  const zip = await JSZip.loadAsync(await file.arrayBuffer());
  const manifestFile = zip.file(/(^|\/)manifest\.json$/i)?.[0];
  if (!manifestFile) {
    throw new Error('manifest.json not found in zip file');
  }
  return manifestFile.async('text');
}

function inferServerType(loaderId: string): ServerType {
  const normalized = loaderId.toLowerCase();
  if (normalized.includes('forge')) {
    return 'forge';
  }
  if (normalized.includes('fabric')) {
    return 'fabric';
  }
  return 'vanilla';
}

function slugifyWorldName(name: string): string {
  const trimmed = name.trim().toLowerCase();
  if (!trimmed) {
    return '';
  }
  const slug = trimmed.replace(/[^a-z0-9]+/g, '-').replace(/(^-|-$)+/g, '');
  return slug || trimmed;
}

function ServerDetailModal({ server, onClose }: { server: ServerInfo; onClose: () => void }) {
  const meta = server.metadata;
  const statusClass = server.status === 'running' ? 'status-running' : server.status === 'stopped' ? 'status-stopped' : 'status-unknown';
  const modsDisplay = formatMods(meta?.mods, activePrismMods(meta));
  const [command, setCommand] = useState('');
  const [lastResponse, setLastResponse] = useState<string | null>(null);

  const rconMutation = useMutation({
    mutationFn: (cmd: string) => sendRconCommand(server.worldName, cmd),
    onSuccess: (data) => {
      setLastResponse(data.response || '(no response)');
    },
  });

  const rconDisabled = !meta?.enableRcon;

  return (
    <Modal onClose={onClose} ariaLabel={`Details for server ${server.worldName}`}>
      <div className="modal-header">
        <div>
          <p className="modal-eyebrow">Server details</p>
          <h3 className="modal-title">{server.worldName}</h3>
          <p className="muted small-text">Click anywhere outside to close.</p>
        </div>
        <button type="button" className="icon-button" onClick={onClose} aria-label="Close">
          {CloseIcon}
        </button>
      </div>
      <div className="server-detail-grid">
        <div className="detail-card">
          <p className="muted">Status</p>
          <div className={`status-badge ${statusClass}`}>{server.status ?? 'unknown'}</div>
        </div>
        <div className="detail-card">
          <p className="muted">Type</p>
          <span className={`type-badge type-${meta?.type ?? 'unknown'}`}>{meta?.type ?? '—'}</span>
        </div>
        <div className="detail-card">
          <p className="muted">Version</p>
          <p className="detail-value">{meta?.version ?? '—'}</p>
          {meta?.prismForgeVersion && <p className="muted">Prism pack requests Forge {meta.prismForgeVersion}</p>}
        </div>
        <div className="detail-card">
          <p className="muted">Port</p>
          <p className="detail-value">{meta?.port ?? '25565'}</p>
        </div>
        <div className="detail-card">
          <p className="muted">Compose file</p>
          <p className="detail-value">{server.hasCompose ? 'Available' : 'Missing'}</p>
        </div>
        <div className="detail-card">
          <p className="muted">Memory</p>
          <p className="detail-value">{meta?.maxMemory || meta?.minMemory || '—'}</p>
        </div>
      </div>
      <div className="detail-card wide">
        <p className="muted">Mods</p>
        <p className="detail-value" title={modsDisplay.title || undefined}>
          {modsDisplay.display}
        </p>
      </div>
      <div className="detail-card wide">
        <div className="rcon-header">
          <div>
            <p className="muted">RCON Console</p>
            <p className="muted small-text">
              {rconDisabled
                ? 'Enable RCON on this server to send commands.'
                : 'Commands execute on the running server.'}
            </p>
          </div>
          {rconDisabled && <span className="pill">Disabled</span>}
        </div>
        <form
          className="rcon-placeholder"
          onSubmit={(e) => {
            e.preventDefault();
            if (!command.trim() || rconDisabled) return;
            setLastResponse(null);
            rconMutation.mutate(command.trim());
          }}
        >
          <textarea
            placeholder={
              rconDisabled
                ? 'RCON is disabled for this server.'
                : 'Type an RCON command, e.g., time set day'
            }
            value={command}
            onChange={(e) => setCommand(e.target.value)}
            disabled={rconDisabled || rconMutation.isPending}
          />
          <button
            type="submit"
            className="btn-secondary"
            disabled={rconDisabled || rconMutation.isPending || !command.trim()}
          >
            {rconMutation.isPending ? (
              <>
                <span className="spinner-small"></span>
                Sending…
              </>
            ) : (
              <>
                <span>📡</span>
                Send command
              </>
            )}
          </button>
        </form>
        {rconMutation.isError && (
          <p className="error">Failed to run command: {(rconMutation.error as Error).message}</p>
        )}
        {lastResponse !== null && (
          <div className="rcon-response">
            <p className="muted">Response</p>
            <pre>{lastResponse || '(empty response)'}</pre>
          </div>
        )}
      </div>
    </Modal>
  );
}

const MOD_DISPLAY_LIMIT = 6;
function activePrismMods(meta?: ServerMetadata) {
  const disabled = new Set(meta?.disabledPrismMods);
  return meta?.importedMods?.filter((mod) => !disabled.has(mod));
}

function formatMods(mods: ModSpec[] = [], importedMods: string[] = []) {
  const names = [
    ...importedMods,
    ...mods.map((mod) => mod.name || (mod.curseforge?.projectId ? `#${mod.curseforge.projectId}` : 'mod')),
  ].sort(compareModNames);
  if (names.length === 0) {
    return { display: '—', title: '' };
  }

  const title = names.join(', ');
  const visible = names.slice(0, MOD_DISPLAY_LIMIT);
  const remaining = names.length - visible.length;
  const display = remaining > 0 ? `${visible.join(', ')} (+${remaining} more)` : visible.join(', ');

  return { display, title };
}

function parseModsInput(modsText: string) {
  return modsText
    .split(',')
    .map((m) => m.trim())
    .filter(Boolean);
}

function modsFromMetadata(mods?: ModSpec[]): ModInput[] {
  if (!mods || mods.length === 0) {
    return [];
  }

  return mods
    .map((mod) => {
      if (!mod.curseforge?.projectId) {
        return null;
      }
      return {
        projectId: mod.curseforge.projectId,
        fileId: mod.curseforge.fileId,
        version: mod.curseforge.gameVersion || '',
        name: mod.name,
      } as ModInput;
    })
    .filter(Boolean) as ModInput[];
}

function modInputName(mod: ModInput) {
  return mod.name || `Project #${mod.projectId}`;
}

function formatModInput(mod: ModInput) {
  const filePart = mod.fileId ? `:${mod.fileId}` : '';
  const versionPart = mod.version ? `@${mod.version}` : '';
  return `${mod.projectId}${filePart}${versionPart}`;
}

function buildEditFormState(meta?: ServerMetadata): EditFormState {
  return {
    maxMemory: (meta?.maxMemory || meta?.minMemory || '').trim(),
    mods: modsFromMetadata(meta?.mods),
    disabledPrismMods: new Set(meta?.disabledPrismMods),
    newMod: { projectId: '', fileId: '', version: '' },
    addError: null,
    enableRcon: meta?.enableRcon ?? false,
    rconPort: (meta?.rconPort || '').trim(),
    rconPassword: (meta?.rconPassword || 'minecraft').trim(),
  };
}

function Modal({
  children,
  onClose,
  ariaLabel,
}: {
  children: ReactNode;
  onClose: () => void;
  ariaLabel: string;
}) {
  return createPortal(
    <div className="modal-backdrop" role="presentation" onClick={onClose}>
      <div
        className="modal"
        role="dialog"
        aria-modal="true"
        aria-label={ariaLabel}
        onClick={(e) => e.stopPropagation()}
      >
        {children}
      </div>
    </div>,
    document.body,
  );
}

const PlayIcon = (
  <svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true">
    <path fill="currentColor" d="M8 5v14l11-7z" />
  </svg>
);

const StopIcon = (
  <svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true">
    <path fill="currentColor" d="M6 6h12v12H6z" />
  </svg>
);

const TrashIcon = (
  <svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true">
    <path
      fill="currentColor"
      d="M9 3h6l1 1h4v2H4V4h4l1-1zm1 6h2v8h-2V9zm4 0h2v8h-2V9zM6 7h12v12a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2V7z"
    />
  </svg>
);

const SpinnerIcon = (
  <svg viewBox="0 0 24 24" width="18" height="18" className="spin" aria-hidden="true">
    <circle cx="12" cy="12" r="10" stroke="currentColor" strokeWidth="4" fill="none" opacity="0.25" />
    <path
      fill="currentColor"
      d="M22 12a10 10 0 0 1-10 10v-4a6 6 0 0 0 6-6h4z"
    />
  </svg>
);

const EditIcon = (
  <svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true">
    <path
      fill="currentColor"
      d="M3 17.25V21h3.75L17.81 9.94l-3.75-3.75L3 17.25zm2.92 2.17H5v-0.92l9.06-9.06 0.92 0.92L5.92 19.42zM20.71 5.63l-2.34-2.34a1.003 1.003 0 0 0-1.42 0l-1.83 1.83 3.75 3.75 1.84-1.84a1.003 1.003 0 0 0 0-1.4z"
    />
  </svg>
);

const CloseIcon = (
  <svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true">
    <path fill="currentColor" d="M18.3 5.71 12 12l6.3 6.29-1.42 1.42L10.59 13.41 4.3 19.71 2.89 18.3 9.17 12 2.89 5.71 4.3 4.29l6.29 6.29 6.29-6.29z" />
  </svg>
);
