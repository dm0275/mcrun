import { FormEvent, KeyboardEvent, useEffect, useId, useRef, useState } from 'react';
import { Modal } from './Modal';
import { WorldAccess } from './WorldAccess';
import { PlayerPack } from './PlayerPack';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ModManager, ModSelection, initialMods } from './ModManager';
import {
  Identity,
  addServerMount,
  createServer,
  deleteServer,
  discardPrismImport,
  getCapabilities,
  listServers,
  UpdateServerPayload,
  ServerInfo,
  ServerMetadata,
  ServerType,
  updateServer,
  startServer,
  stopServer,
  sendRconCommand,
  setLANDiscovery,
  uploadPrismZip,
} from './api';
import { CopyButton } from './CopyButton';
import { ServerLogs } from './ServerLogs';
import './App.css';

interface CreateFormState {
  worldName: string;
  type: ServerType;
  version: string;
  maxMemory: string;
  port: string;
  seed: string;
  selection: ModSelection;
  showInLanGames: boolean;
  enableRcon: boolean;
  rconPort: string;
  rconPassword: string;
}

interface EditFormState {
  maxMemory: string;
  enableRcon: boolean;
  rconPort: string;
  rconPassword: string;
}

const initialCreateState: CreateFormState = {
  worldName: '',
  type: 'vanilla',
  version: '',
  maxMemory: '3G',
  port: '',
  seed: '',
  selection: initialMods(),
  showInLanGames: true,
  enableRcon: false,
  rconPort: '',
  rconPassword: '',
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

export default function App({ account, identity }: { account: React.ReactNode; identity: Identity }) {
  const admin = identity.role === 'admin';
  const allowed = (action: string) => admin || identity.capabilities?.includes(action) === true;
  const canCreate = allowed('create') && allowed('view.own');
  const quotas = identity.quotas;
  const limits = quotas ? [
    quotas.maxOwned && `${quotas.maxOwned} worlds`,
    quotas.maxRunning && `${quotas.maxRunning} running`,
    quotas.maxMemoryMiB && `${quotas.maxMemoryMiB} MiB per world`,
    quotas.maxTotalMemoryMiB && `${quotas.maxTotalMemoryMiB} MiB combined heap`,
    quotas.maxStorageMiB && `${quotas.maxStorageMiB} MiB storage`,
  ].filter(Boolean) : [];
  const [createForm, setCreateForm] = useState<CreateFormState>(initialCreateState);
  const queryClient = useQueryClient();
  const [selectedWorld, setSelectedWorld] = useState('');
  const [showCreate, setShowCreate] = useState(false);
  const [prismWorld, setPrismWorld] = useState('');
  const [prismMods, setPrismMods] = useState<Set<string>>(new Set());
  const [prismMountDirs, setPrismMountDirs] = useState<Set<string>>(new Set());
  const [folderFilter, setFolderFilter] = useState('');
  const prismUpload = useMutation({
    mutationFn: uploadPrismZip,
    onSuccess: (preview, file) => {
      setPrismWorld('');
      setPrismMods(new Set(preview.mods));
      setPrismMountDirs(new Set(allowed('update.own') ? preview.defaultMountDirs ?? [] : []));
      setFolderFilter('');
      setCreateForm((prev) => ({
        ...prev,
        worldName: prev.worldName || slugifyWorldName(file.name.replace(/\.zip$/i, '')),
      }));
    },
  });
  const prism = prismUpload.data;
  const incompatibleSelection = !prism && createForm.type === 'vanilla' &&
    (createForm.selection.mods.length > 0 || createForm.selection.files.length > 0);
  const visibleMountDirs = prism?.mountDirs.filter((dir) => dir.toLowerCase().includes(folderFilter.trim().toLowerCase())) ?? [];

  const { data: capabilities } = useQuery({
    queryKey: ['capabilities'],
    queryFn: getCapabilities,
    staleTime: 60_000,
    retry: false,
  });
  const lanDiscoveryAvailable = capabilities?.lanDiscovery === true;

  const createMutation = useMutation({
    mutationFn: () =>
      createServer({
        worldName: createForm.worldName.trim(),
        type: prism ? 'forge' : createForm.type,
        version: prism ? `forge-${prism.minecraftVersion}` : createForm.version.trim() || undefined,
        maxMemory: createForm.maxMemory.trim() || undefined,
        minMemory: createForm.maxMemory.trim() || undefined,
        port: createForm.port.trim() || undefined,
        seed: prismWorld ? undefined : createForm.seed.trim() || undefined,
        mods: createForm.selection.mods,
        files: createForm.selection.files,
        prismImportId: prism?.id,
        prismWorld: prismWorld || undefined,
        prismMods: prism ? Array.from(prismMods) : undefined,
        prismMountDirs: prism ? Array.from(prismMountDirs) : undefined,
        showInLanGames: lanDiscoveryAvailable ? createForm.showInLanGames : undefined,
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
    mutationFn: updateServer,
    onSettled: () => queryClient.invalidateQueries({ queryKey: ['servers'] }),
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
  const servers = serversQuery.data ?? [];
  const server = servers.find((item) => item.worldName === selectedWorld) ?? servers[0];
  const lifecycleAction = [startMutation, stopMutation, deleteMutation]
    .filter((mutation) => mutation.variables === server?.worldName)
    .sort((a, b) => b.submittedAt - a.submittedAt)[0];

  const findRunningPortConflict = (port: string, excludeWorld: string) =>
    serversQuery.data?.find(
      (server) => server.status === 'running' && server.worldName !== excludeWorld &&
        (server.metadata?.port === port || (server.metadata?.enableRcon && server.metadata.rconPort === port)),
    );

  const onSubmitCreate = (event: FormEvent) => {
    event.preventDefault();
    if (!createForm.worldName.trim() || prismUpload.isPending || incompatibleSelection) {
      return;
    }
    createMutation.mutate(undefined, {
      onSuccess: (result) => {
        setSelectedWorld(result.worldName);
        setShowCreate(false);
        setCreateForm(initialCreateState);
        prismUpload.reset();
        setPrismWorld('');
        setPrismMods(new Set());
        setPrismMountDirs(new Set());
      },
    });
  };

  const closeCreate = () => {
    if (!createMutation.isPending && !prismUpload.isPending) setShowCreate(false);
  };

  return (
    <main className="app-shell">
      <header className="app-header">
        <h1 className="app-title"><span className="grass-block" aria-hidden="true" />mcrun</h1>
        {canCreate && <button type="button" className="btn-primary" onClick={() => {
          createMutation.reset();
          setShowCreate(true);
        }}>New server</button>}
        {account}
      </header>

      {canCreate && showCreate && (
        <Modal onClose={closeCreate} ariaLabel="Create new server">
          <div className="modal-header">
            <h2 className="modal-title">New server</h2>
            <button type="button" className="icon-button" onClick={closeCreate} disabled={createMutation.isPending || prismUpload.isPending} aria-label="Close">
              {CloseIcon}
            </button>
          </div>
          <form className="create-form" onSubmit={onSubmitCreate}>
            {limits.length > 0 && <p className="account-limits"><strong>Account limits</strong> · {limits.join(' · ')}</p>}
            {allowed('import') && allowed('mods.own') && <label>
              Import Prism Launcher ZIP
              <input
                type="file"
                accept=".zip,application/zip"
                disabled={prismUpload.isPending || Boolean(prism) || createMutation.isPending}
                onChange={(event) => {
                  const file = event.currentTarget.files?.[0];
                  event.currentTarget.value = '';
                  if (file) {
                    prismUpload.mutate(file);
                  }
                }}
              />
              <small className="helper-text">Include mods in your Prism export. Include saves to start from an existing world.</small>
            </label>}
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
                      setPrismWorld('');
                      setPrismMods(new Set());
                      setPrismMountDirs(new Set());
                      createMutation.reset();
                    }}
                  >
                    Remove ZIP
                  </button>
                </div>
                {!prism.imageForgeVersion ? (
                  <p className="info" role="status">
                    Couldn’t verify the local image’s Forge version. MC Run will check the server when it starts.
                  </p>
                ) : prism.imageForgeVersion !== prism.forgeVersion && (
                  <p className="info" role="status">
                    The server image uses Forge {prism.imageForgeVersion}. Mods that require Forge {prism.forgeVersion} may fail to load.
                  </p>
                )}
                {prism.worlds?.length > 0 && (
                  <label>
                    Starting world
                    <select
                      value={prismWorld}
                      disabled={createMutation.isPending}
                      onChange={(event) => setPrismWorld(event.target.value)}
                    >
                      <option value="">Generate a new world</option>
                      {prism.worlds.map((world) => (
                        <option key={world} value={world}>Import saved world — {world}</option>
                      ))}
                    </select>
                  </label>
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
                {allowed('update.own') && prism.mountDirs.length > 0 && (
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

            {!prismWorld && (
              <label>
                Seed (optional)
                <input
                  type="text"
                  value={createForm.seed}
                  onChange={(e) => setCreateForm({ ...createForm, seed: e.target.value })}
                  placeholder="Leave blank for random"
                />
              </label>
            )}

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

            {lanDiscoveryAvailable && (
              <label className="checkbox-row">
                <input
                  type="checkbox"
                  checked={createForm.showInLanGames}
                  onChange={(e) => setCreateForm({ ...createForm, showInLanGames: e.target.checked })}
                />
                Show in LAN Games
              </label>
            )}

            {allowed('rcon.own') && <div className="inline-fields">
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
                  autoComplete="new-password"
                  placeholder="Generate automatically"
                  pattern=".*\S.*"
                  disabled={!createForm.enableRcon}
                />
              </label>
            </div>}

            {allowed('mods.own') && <ModManager
              allowUpload={allowed('upload')}
              loader={prism ? 'forge' : createForm.type}
              version={prism?.minecraftVersion || createForm.version}
              selection={createForm.selection}
              onChange={(selection) => setCreateForm((prev) => ({ ...prev, selection }))}
              busy={createMutation.isPending || prismUpload.isPending}
            />}

            <button type="submit" className="btn-primary" disabled={createMutation.isPending || prismUpload.isPending || incompatibleSelection}>
              {createMutation.isPending ? (
                <>
                  <span className="spinner-small"></span>
                  Creating server…
                </>
              ) : (
                <>
                  Create server
                </>
              )}
            </button>

            {createMutation.isError && (
              <p className="error">{createMutation.error.message}</p>
            )}
          </form>
        </Modal>
      )}
      {createMutation.data && (
        <p className={createMutation.data.warning ? 'workspace-alert' : 'workspace-notice'} role="status">
          {createMutation.data.warning ?? `${createMutation.data.worldName} is ${createMutation.data.status}.`}
        </p>
      )}

      <div className="workspace-shell">
        <aside className="workspace-sidebar" aria-label="Servers">
          <div className="servers-header">
            <h2>Servers</h2>
            <button
              type="button"
              className="btn-refresh"
              disabled={serversQuery.isRefetching}
              onClick={() => serversQuery.refetch()}
              title="Refresh server list"
            >
              {serversQuery.isRefetching ? 'Refreshing…' : 'Refresh'}
            </button>
          </div>
          {serversQuery.isLoading && <p className="muted" role="status">Loading servers…</p>}
          {serversQuery.isError && <p className="error" role="alert">{serversQuery.error.message}</p>}
          <nav className="world-list" aria-label="Server list">
            {servers.map((item) => (
              <button
                key={item.worldName}
                type="button"
                className="world-list-item"
                aria-pressed={server?.worldName === item.worldName}
                onClick={() => setSelectedWorld(item.worldName)}
              >
                <span className={`world-block world-block--${item.metadata?.type ?? 'vanilla'}`} aria-hidden="true" />
                <span className="world-list-name">
                  <strong>{item.worldName}</strong>
                  <small>{item.metadata?.version ? (
                    <><span className="server-type">{item.metadata.type}</span> · {displayVersion(item.metadata.version)}</>
                  ) : 'Version unavailable'}</small>
                </span>
                <ServerStatus status={item.status} />
              </button>
            ))}
          </nav>
        </aside>
        {server ? (
          <ServerWorkspace
            key={server.worldName + JSON.stringify(server.capabilities)}
            admin={admin}
            allowUpload={allowed('upload')}
            server={server}
            gameHost={capabilities?.gameHost ?? window.location.hostname}
            lanDiscoveryAvailable={lanDiscoveryAvailable}
            onStart={() => startMutation.mutate(server.worldName)}
            onStop={() => stopMutation.mutate(server.worldName)}
            onDelete={() => deleteMutation.mutate(server.worldName)}
            actionError={lifecycleAction?.error?.message ?? null}
            onUpdate={async (payload, options) => {
              await updateMutation.mutateAsync(payload);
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
        ) : (
          <section className="workspace-empty">
            <span className="grass-block" aria-hidden="true" />
            <h2>{serversQuery.isLoading ? 'Loading servers…' : serversQuery.isError ? 'Servers unavailable' : canCreate ? 'No servers yet' : 'No assigned servers'}</h2>
            {serversQuery.isSuccess && !canCreate && <p className="muted">Ask a world owner or administrator for access.</p>}
            {serversQuery.isSuccess && canCreate && <button type="button" className="btn-primary" onClick={() => setShowCreate(true)}>Create a server</button>}
          </section>
        )}
      </div>
    </main>
  );
}

interface ServerWorkspaceProps {
  admin: boolean;
  allowUpload: boolean;
  gameHost: string;
  lanDiscoveryAvailable: boolean;
  server: ServerInfo;
  onStart: () => void;
  onStop: () => void;
  onDelete: () => void;
  onUpdate: (payload: UpdateServerPayload, options?: { onSuccess?: () => void }) => void | Promise<void>;
  onRestart: (payload: { worldName: string; status?: string }) => void;
  queryClient: ReturnType<typeof useQueryClient>;
  startBusy: boolean;
  stopBusy: boolean;
  deleteBusy: boolean;
  actionError: string | null;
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

const workspaceSections = ['Overview', 'Mods', 'Folders', 'Console', 'Logs', 'Settings', 'Access'] as const;

const editTabs = [
  { id: 'settings', label: 'Server settings' },
  { id: 'folders', label: 'Folders' },
] as const;

type EditTab = (typeof editTabs)[number]['id'];

function ServerWorkspace({
  server, admin, allowUpload,
  gameHost,
  lanDiscoveryAvailable,
  onStart,
  onStop,
  onDelete,
  onUpdate,
  onRestart,
  queryClient,
  startBusy,
  stopBusy,
  deleteBusy,
  actionError,
  updateBusy,
  updateError,
  restartBusy,
  restartError,
  restartSuccess,
  resetRestart,
  resetUpdate,
  portConflict,
  rconConflict,
}: ServerWorkspaceProps) {
  const can = (action: string) => admin || server.capabilities?.includes(action) === true;
  const canRestart = can('start') && can('stop');
  const sections = workspaceSections.filter(name => ({
    Overview: true, Mods: can('mods'), Folders: can('update'), Console: can('rcon'),
    Logs: can('logs'), Settings: can('update'), Access: can('access') && !!server.metadata,
  })[name]);
  const meta: ServerMetadata | undefined = server.metadata;
  const addressHost = gameHost.includes(':') && !gameHost.startsWith('[') ? `[${gameHost}]` : gameHost;
  const gameAddress = server.gamePort ? `${addressHost}:${server.gamePort}` : undefined;
  const supportsPack = gameAddress && meta?.type === 'forge' && meta.version === 'forge-1.20.1';
  const connectionHeading = useId();
  const lanMutation = useMutation({
    mutationFn: (enabled: boolean) => setLANDiscovery(server.worldName, enabled),
    onSuccess: ({ showInLanGames }) => {
      queryClient.setQueryData<ServerInfo[]>(['servers'], (servers) => servers?.map((item) =>
        item.worldName === server.worldName && item.metadata
          ? { ...item, metadata: { ...item.metadata, showInLanGames } }
          : item,
      ));
    },
  });
  const [section, setSection] = useState<(typeof workspaceSections)[number]>('Overview');
  const [isEditing, setIsEditing] = useState(false);
  const [editTab, setEditTab] = useState<EditTab>('settings');
  const editTabsId = useId();
  const editScroll = useRef<HTMLDivElement>(null);
  const [pendingRestart, setPendingRestart] = useState(false);
  const [confirmDeleteOpen, setConfirmDeleteOpen] = useState(false);
  const [deleteInitiated, setDeleteInitiated] = useState(false);
  const [editForm, setEditForm] = useState<EditFormState>(() => buildEditFormState(meta));
  const [modDraft, setModDraft] = useState<ModSelection | null>(null);
  const [modsSaved, setModsSaved] = useState(false);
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
  const isRunning = ['running', 'paused', 'restarting'].includes(server.status ?? '');
  const lifecycleBusy = startBusy || stopBusy || restartBusy;
  const startDisabled = lifecycleBusy || Boolean(portConflict || rconConflict);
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
    if (editScroll.current) editScroll.current.scrollTop = 0;
  }, [editTab]);

  const handleOpenEdit = () => {
    resetUpdate();
    resetRestart();
    setMountPath('');
    mountMutation.reset();
    setEditForm(buildEditFormState(meta));
    setEditTab(section === 'Folders' ? 'folders' : 'settings');
    setIsEditing(true);
  };

  const handleEditTabKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const current = editTabs.findIndex(({ id }) => id === editTab);
    const count = editTabs.length;
    let next: number;
    switch (event.key) {
      case 'ArrowLeft': next = (current - 1 + count) % count; break;
      case 'ArrowRight': next = (current + 1) % count; break;
      case 'Home': next = 0; break;
      case 'End': next = count - 1; break;
      default: return;
    }
    event.preventDefault();
    setEditTab(editTabs[next].id);
    event.currentTarget.querySelectorAll<HTMLButtonElement>('[role="tab"]')[next]?.focus();
  };

  const handleCloseEdit = () => {
    if (editBusy) return;
    resetUpdate();
    setIsEditing(false);
    setEditForm(buildEditFormState(meta));
  };

  const saveMods = async () => {
    if (!modDraft || editBusy) return;
    resetRestart();
    try {
      await onUpdate({ worldName: server.worldName, ...modDraft }, {
        onSuccess: () => {
          setModDraft(null);
          setModsSaved(true);
          if (isRunning) setPendingRestart(true);
        },
      });
    } catch {
      // Keep the draft and selected files available for corrections or retry.
    }
  };

  const handleUpdateSubmit = async (event: FormEvent) => {
    event.preventDefault();
    if (editBusy) return;
    const normalizedMax = editForm.maxMemory.trim();
    try {
      await onUpdate(
        {
          worldName: server.worldName,
          maxMemory: normalizedMax || undefined,
          minMemory: normalizedMax || undefined,
          enableRcon: can('rcon') ? editForm.enableRcon : undefined,
          rconPort: can('rcon') && editForm.enableRcon ? editForm.rconPort.trim() || 'auto' : undefined,
          rconPassword: can('rcon') && editForm.enableRcon ? editForm.rconPassword.trim() || undefined : undefined,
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
      <section className="workspace-main" aria-label={`${server.worldName} workspace`}>
        <header className="world-header">
          <WorldLandscape />
          <div className="world-title">
            {meta?.version && <p><span className="server-type">{meta.type}</span> · {displayVersion(meta.version)}</p>}
            <h2>{server.worldName}</h2>
          </div>
          <div className="world-actions">
            {can(isRunning ? 'stop' : 'start') && <button type="button" className="btn-primary" onClick={isRunning ? onStop : onStart} disabled={isRunning ? lifecycleBusy : startDisabled}>
              {isRunning ? (stopBusy ? 'Stopping…' : 'Stop server') : (startBusy ? 'Starting…' : 'Start server')}
            </button>}
            {can('update') && <button type="button" className="btn-secondary" disabled={editBusy || lifecycleBusy} onClick={handleOpenEdit}>
              Edit server config
            </button>}
            {(canRestart || can('delete')) && <details className="server-actions-menu">
              <summary aria-label="More server actions">More</summary>
              <div className="server-actions-popover">
                {canRestart && <button type="button" className="btn-secondary" disabled={startDisabled} onClick={handleRestart}>
                  {restartBusy ? 'Restarting…' : 'Restart server'}
                </button>}
                {can('delete') && <button type="button" className="danger-button" disabled={deleteBusy || lifecycleBusy} onClick={() => setConfirmDeleteOpen(true)}>
                  Delete server
                </button>}
              </div>
            </details>}
          </div>
        </header>

        {Boolean(portConflict || rconConflict) && <p role="status" className="workspace-alert">{startTitle}</p>}
        {actionError && <p role="alert" className="workspace-alert">{actionError}</p>}
        {!isEditing && restartError && <p role="alert" className="workspace-alert">{restartError}</p>}
        {canRestart && !isEditing && pendingRestart && (
          <div className="workspace-alert workspace-restart" role="status">
            <strong>Restart required</strong>
            <button type="button" onClick={() => setPendingRestart(false)}>Later</button>
            <button type="button" className="btn-secondary" disabled={startDisabled} onClick={handleRestart}>Restart now</button>
          </div>
        )}

        <nav className="workspace-tabs" aria-label="Server sections">
          {sections.map((name) => (
            <button type="button" key={name} aria-pressed={section === name} onClick={() => setSection(name)}>{name}</button>
          ))}
        </nav>

        <div className="workspace-section" aria-label={section}>
          {section === 'Overview' && (
            <>
              <dl className="world-facts">
                <div><dt>Status</dt><dd><ServerStatus status={server.status} /></dd></div>
                {can('update') && <div><dt>Memory</dt><dd>{meta?.maxMemory || meta?.minMemory || '—'}</dd></div>}
                {can('update') && <div><dt>Compose file</dt><dd>{server.hasCompose ? 'Available' : 'Missing'}</dd></div>}
              </dl>
              <section className="world-connection" aria-labelledby={connectionHeading}>
                <h3 id={connectionHeading}>Connect to this server</h3>
                {gameAddress
                  ? <ServerAddress key={gameAddress} address={gameAddress} />
                  : <p>Game port unavailable.</p>}
              </section>
              {supportsPack && can('pack') && <PlayerPack canEdit={can('mods')} world={server.worldName} disabled={!!modDraft || editBusy} />}
              {meta?.type === 'forge' && meta.loaderVersion && <p className="muted">Last detected Forge {meta.loaderVersion}.</p>}
              {meta?.prismForgeVersion && meta.prismForgeVersion !== meta.loaderVersion && (
                <p className="muted">Original import requested Forge {meta.prismForgeVersion}.</p>
              )}
            </>
          )}
          {section === 'Mods' && (meta ? (
            <>
              <ModManager
                allowUpload={allowUpload}
                loader={meta.type}
                version={meta.version}
                selection={modDraft ?? initialMods(meta)}
                metadata={meta}
                busy={editBusy || lifecycleBusy}
                onChange={(selection) => {
                  setModDraft(selection);
                  setModsSaved(false);
                  resetUpdate();
                }}
              />
              {modDraft && (
                <div className="mod-save">
                  <span>Unsaved changes</span>
                  <button type="button" disabled={editBusy} onClick={() => {
                    setModDraft(null);
                    resetUpdate();
                  }}>Discard changes</button>
                  <button type="button" className="btn-primary" disabled={editBusy || lifecycleBusy} onClick={saveMods}>
                    {updateBusy ? 'Saving…' : 'Save changes'}
                  </button>
                </div>
              )}
              {modDraft && updateError && <p role="alert" className="error">{updateError}</p>}
              {modsSaved && !pendingRestart && <p role="status" className="info">Mod changes saved.</p>}
              {supportsPack && can('pack') && <PlayerPack canEdit={can('mods')} world={server.worldName} disabled={!!modDraft || editBusy} />}
            </>
          ) : <p className="muted">Server metadata is required to manage mods.</p>)}
          {section === 'Folders' && (
            <>
              <h3>Mounted folders</h3>
              {meta?.mountDirs?.length ? (
                <ul className="workspace-folders">{meta.mountDirs.map((dir) => <li key={dir}><code>{dir}/</code></li>)}</ul>
              ) : <p className="muted">No additional folders mounted.</p>}
            </>
          )}
          {section === 'Console' && <ServerConsole server={server} />}
          {section === 'Logs' && (
            lifecycleBusy ? <p role="status">Waiting for the server…</p> : <ServerLogs server={server} />
          )}
          {section === 'Access' && <WorldAccess world={server.worldName} />}
          {section === 'Settings' && (
            <>
              <dl className="world-facts">
                <div><dt>Max memory</dt><dd>{meta?.maxMemory || '—'}</dd></div>
                <div><dt>RCON</dt><dd>{meta?.enableRcon ? 'Enabled' : 'Disabled'}</dd></div>
                {meta?.enableRcon && <div><dt>RCON port</dt><dd><code>{meta.rconPort || '25575'}</code></dd></div>}
              </dl>
              {lanDiscoveryAvailable && meta && server.hasCompose && (
                <label className="checkbox-row">
                  <input
                    type="checkbox"
                    checked={meta.showInLanGames ?? true}
                    disabled={lanMutation.isPending || lifecycleBusy || deleteBusy}
                    onChange={(event) => lanMutation.mutate(event.target.checked)}
                  />
                  Show in LAN Games
                </label>
              )}
              {lanMutation.error && <p role="alert" className="workspace-alert">{lanMutation.error.message}</p>}
            </>
          )}
        </div>
      </section>

      {isEditing && (
        <Modal onClose={handleCloseEdit} ariaLabel={`Edit server ${server.worldName}`} editor>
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
            <div
              className="server-edit-tabs"
              role="tablist"
              aria-label="Edit server configuration"
              onKeyDown={handleEditTabKeyDown}
            >
              {editTabs.map(({ id, label }) => (
                <button
                  key={id}
                  type="button"
                  role="tab"
                  id={`${editTabsId}-tab-${id}`}
                  aria-controls={`${editTabsId}-panel-${id}`}
                  aria-selected={editTab === id}
                  tabIndex={editTab === id ? 0 : -1}
                  onClick={() => setEditTab(id)}
                >
                  {label}
                </button>
              ))}
            </div>
            <div className="server-edit-scroll" ref={editScroll}>
              <section
                className="server-edit-grid"
                role="tabpanel"
                id={`${editTabsId}-panel-settings`}
                aria-labelledby={`${editTabsId}-tab-settings`}
                hidden={editTab !== 'settings'}
              >
                <label>
                  Max memory
                  <input
                    type="text"
                    value={editForm.maxMemory}
                    onChange={(e) => setEditForm({ ...editForm, maxMemory: e.target.value })}
                    placeholder="3G"
                  />
                </label>
                {can('rcon') && <div className="mod-list-card">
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
                        placeholder={meta?.enableRcon ? 'Leave blank to keep password' : 'Generate automatically'}
                        autoComplete="new-password"
                        pattern=".*\S.*"
                        disabled={!editForm.enableRcon}
                      />
                    </label>
                  </div>
                </div>}
              </section>
              <section
                className="server-edit-folders"
                role="tabpanel"
                id={`${editTabsId}-panel-folders`}
                aria-labelledby={`${editTabsId}-tab-folders`}
                hidden={editTab !== 'folders'}
              >
                {meta && server.hasCompose ? (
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
                ) : (
                  <p className="muted">Mounted folders are unavailable for this server.</p>
                )}
              </section>
            </div>
            <div className="server-editor-footer">
              {updateError && <p className="error action-feedback" role="alert">{updateError}</p>}
              <div className="server-edit-actions">
                <button type="submit" className="btn-primary" disabled={editBusy}>
                  {updateBusy ? (
                    <>
                      <span className="spinner-small"></span>
                      Saving…
                    </>
                  ) : 'Save changes'}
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
              {canRestart && pendingRestart && (
                <div className="editor-restart" role="status">
                  <strong>{restartBusy ? 'Restarting…' : 'Restart required'}</strong>
                  <div className="editor-restart-actions">
                    <button
                      type="button"
                      className="btn-secondary"
                      onClick={handleRestart}
                      disabled={editBusy}
                    >
                      Restart now
                    </button>
                    <button
                      type="button"
                      className="btn-secondary"
                      onClick={handleCloseEdit}
                      disabled={restartBusy}
                    >
                      Later
                    </button>
                  </div>
                </div>
              )}
              {restartError && <p className="error action-feedback" role="alert">{restartError}</p>}
            </div>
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

function slugifyWorldName(name: string): string {
  const trimmed = name.trim().toLowerCase();
  if (!trimmed) {
    return '';
  }
  const slug = trimmed.replace(/[^a-z0-9]+/g, '-').replace(/(^-|-$)+/g, '');
  return slug || trimmed;
}

function displayVersion(version: string) {
  return version.replace(/^(forge|fabric)-/i, '');
}

function ServerAddress({ address }: { address: string }) {
  const text = useRef<HTMLElement>(null);
  return (
    <>
      <div className="server-address">
        <code ref={text}>{address}</code>
        <CopyButton text={text} label="Copy server address" />
      </div>
      <p>
        In Minecraft, go to <strong>Multiplayer → Add Server</strong> to save this server,
        or <strong>Direct Connection</strong> to join immediately.
      </p>
    </>
  );
}

function ServerStatus({ status = 'unknown' }: { status?: string }) {
  const tone = status === 'running' ? 'running' : status === 'stopped' || status === 'exited' ? 'stopped' : 'unknown';
  return <span className={`status-badge status-${tone}`}>{status}</span>;
}

const landscape = [
  '.............ee.....',
  '.......e....eeeee...',
  '.....aabe..eebbbba..',
  '....aabbbbaaaabbbb.a',
  '..abbaaaaaabbbbaaaaa',
  '.bccdcbcbcccdccbddcc',
  'ccdccdccdcccbccdcccb',
  'cccddcccececccedcccc',
].join('');

export function WorldLandscape() {
  return <div className="world-landscape" aria-hidden="true">{[...landscape].map((tone, index) => <span key={index} data-tone={tone} />)}</div>;
}

function ServerConsole({ server }: { server: ServerInfo }) {
  const [command, setCommand] = useState('');
  const [lastResponse, setLastResponse] = useState<string | null>(null);

  const rconMutation = useMutation({
    mutationFn: (cmd: string) => sendRconCommand(server.worldName, cmd),
    onSuccess: (data) => {
      setLastResponse(data.response || '(no response)');
    },
  });

  const rconDisabled = !server.metadata?.enableRcon;

  return (
    <div>
      <div className="rcon-header">
        <div>
          <h3>RCON console</h3>
          <p className="muted">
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
          aria-label="RCON command"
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
              'Send command'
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
  );
}

function buildEditFormState(meta?: ServerMetadata): EditFormState {
  return {
    maxMemory: (meta?.maxMemory || meta?.minMemory || '').trim(),
    enableRcon: meta?.enableRcon ?? false,
    rconPort: (meta?.rconPort || '').trim(),
    rconPassword: '',
  };
}

const CloseIcon = (
  <svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true">
    <path fill="currentColor" d="M18.3 5.71 12 12l6.3 6.29-1.42 1.42L10.59 13.41 4.3 19.71 2.89 18.3 9.17 12 2.89 5.71 4.3 4.29l6.29 6.29 6.29-6.29z" />
  </svg>
);
