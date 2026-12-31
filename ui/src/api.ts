const API_BASE = '/api';

export type ServerType = 'vanilla' | 'forge' | 'fabric';

export interface CreateServerPayload {
  worldName: string;
  type: ServerType;
  version?: string;
  maxMemory?: string;
  minMemory?: string;
  port?: string;
  seed?: string;
  mods?: ModSpec[];
  files?: File[];
  prismImportId?: string;
  prismWorld?: string;
  prismMods?: string[];
  prismMountDirs?: string[];
  showInLanGames?: boolean;
  enableRcon?: boolean;
  rconPort?: string;
  rconPassword?: string;
}

async function fetchAPI(path: string, init?: RequestInit) {
  const response = await fetch(`${API_BASE}${path}`, {
    headers: {
      ...(init?.body instanceof FormData ? { 'X-Mcrun-Upload': '1' } : { 'Content-Type': 'application/json' }),
    },
    ...init,
  });

  if (response.status === 401 && !path.startsWith('/auth/')) {
    window.dispatchEvent(new Event('mcrun:unauthorized'));
  }
  if (!response.ok) {
    let message = `Request failed with status ${response.status}`;
    try {
      const data = await response.json();
      message = data.error ?? message;
    } catch (_) {
      // ignore JSON parse errors
    }
    throw new Error(message);
  }

  return response;
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetchAPI(path, init);
  if (response.status === 204) {
    return {} as T;
  }

  return (await response.json()) as T;
}

function serverBody(config: object, files?: File[]) {
  if (!files?.length) return JSON.stringify(config);
  const form = new FormData();
  form.append('config', JSON.stringify(config));
  files.forEach((file) => form.append('files', file));
  return form;
}

export function createServer(payload: CreateServerPayload) {
  const { files, ...body } = payload;
  return request<{ status: string; worldName: string; warning?: string }>(`/servers`, {
    method: 'POST',
    body: serverBody(body, files),
  });
}

export interface PrismImport {
  id: string;
  minecraftVersion: string;
  forgeVersion: string;
  imageForgeVersion?: string;
  worlds: string[];
  mods: string[];
  mountDirs: string[];
  defaultMountDirs?: string[];
}

export function uploadPrismZip(file: File) {
  return request<PrismImport>('/imports/prism', {
    method: 'POST',
    headers: { 'Content-Type': 'application/zip' },
    body: file,
  });
}

export function discardPrismImport(id: string) {
  return request<void>(`/imports/prism/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export interface ServerInfo {
  capabilities?: string[];
  worldName: string;
  path?: string;
  hasCompose?: boolean;
  status?: string;
  gamePort?: number;
  metadata?: ServerMetadata;
}

export interface ServerMetadata {
  worldName: string;
  type: string;
  version: string;
  port: string;
  image: string;
  maxMemory?: string;
  minMemory?: string;
  mountDirs?: string[];
  showInLanGames?: boolean;
  mods?: ModSpec[];
  importedMods?: string[];
  disabledPrismMods?: string[];
  prismForgeVersion?: string;
  loaderVersion?: string;
  enableRcon?: boolean;
  rconPort?: string;
  createdAt: string;
  updatedAt: string;
}

export interface ModSpec {
  fileName?: string;
  sha256?: string;
  disabled?: boolean;
  modrinth?: { projectId: string; versionId: string; version: string };
  name?: string;
  source: string;
  url?: string;
  downloadUrl?: string;
  hash?: string;
  curseforge?: {
    projectId: number;
    fileId?: number;
    gameVersion?: string;
    loader?: string;
  };
}

export function listServers() {
  return request<ServerInfo[]>(`/servers`);
}

export async function getServerLogs(world: string, tail: number, signal: AbortSignal) {
  const response = await fetchAPI(`/servers/${encodeURIComponent(world)}/logs?tail=${tail}`, { signal });
  if (response.status === 204) return null;
  return {
    text: await response.text(),
    truncated: response.headers.get('X-Logs-Truncated') === 'true',
  };
}

export function getCapabilities() {
  return request<{ lanDiscovery: boolean; gameHost?: string }>('/capabilities');
}

export interface PackSelection {
  updatedAt: string;
  mods: { name: string; included: boolean; serverOnly?: boolean; clientOptional?: boolean }[];
}

function packPath(world: string) {
  return `/servers/${encodeURIComponent(world)}/prism-pack`;
}

export async function downloadPrismPack(world: string) {
  const response = await fetchAPI(packPath(world));
  if (!response.headers.get('Content-Type')?.startsWith('application/zip')) {
    throw new Error('The server did not return a Prism ZIP.');
  }
  const link = document.createElement('a');
  link.download = `${world}-prism.zip`;
  link.href = URL.createObjectURL(await response.blob());
  link.click();
  window.setTimeout(() => URL.revokeObjectURL(link.href), 60_000);
}

export function getPackMods(world: string) {
  return request<PackSelection>(packPath(world) + '/mods');
}

export function savePackMods(world: string, expectedUpdatedAt: string, excludedMods: string[]) {
  return request<PackSelection>(packPath(world) + '/mods', {
    method: 'PATCH',
    body: JSON.stringify({ expectedUpdatedAt, excludedMods }),
  });
}

export function setLANDiscovery(worldName: string, showInLanGames: boolean) {
  return request<{ showInLanGames: boolean }>(`/servers/${encodeURIComponent(worldName)}/lan-discovery`, {
    method: 'PATCH',
    body: JSON.stringify({ showInLanGames }),
  });
}

export function addServerMount(worldName: string, path: string, archive?: File) {
  const params = new URLSearchParams({ path });
  return request<ServerMetadata>(`/servers/${encodeURIComponent(worldName)}/mounts?${params}`, {
    method: 'POST',
    headers: archive ? { 'Content-Type': 'application/zip' } : undefined,
    body: archive,
  });
}

export function stopServer(worldName: string) {
  return request<{ status: string }>(`/servers/${encodeURIComponent(worldName)}/stop`, {
    method: 'POST',
  });
}

export function startServer(worldName: string) {
  return request<{ status: string }>(`/servers/${encodeURIComponent(worldName)}/start`, {
    method: 'POST',
  });
}

export function deleteServer(worldName: string) {
  return request<{ status: string }>(`/servers/${encodeURIComponent(worldName)}`, {
    method: 'DELETE',
  });
}

export interface UpdateServerPayload {
  expectedUpdatedAt?: string;
  worldName: string;
  maxMemory?: string;
  minMemory?: string;
  mods?: ModSpec[];
  files?: File[];
  disabledPrismMods?: string[];
  enableRcon?: boolean;
  rconPort?: string;
  rconPassword?: string;
}

export function updateServer(payload: UpdateServerPayload) {
  const { worldName, files, ...config } = payload;
  return request<{ status: string; worldName: string; metadata: ServerMetadata }>(
    `/servers/${encodeURIComponent(worldName)}`,
    { method: 'PATCH', body: serverBody(config, files) },
  );
}

export function sendRconCommand(worldName: string, command: string) {
  return request<{ response: string }>(`/servers/${encodeURIComponent(worldName)}/rcon`, {
    method: 'POST',
    body: JSON.stringify({ command }),
  });
}

export interface ModrinthProject {
  project_id: string;
  title: string;
  description: string;
}

export interface ModrinthVersion {
  id: string;
  version_number: string;
  version_type: string;
}

export interface ModTarget {
  loader: string;
  gameVersion: string;
}

export function searchMods(target: ModTarget, q: string, signal: AbortSignal) {
  const params = new URLSearchParams({ ...target, q });
  return request<ModrinthProject[]>(`/mods/modrinth/search?${params}`, { signal });
}

export function modVersions(target: ModTarget, projectId: string, signal: AbortSignal) {
  const params = new URLSearchParams({ ...target, projectId });
  return request<ModrinthVersion[]>(`/mods/modrinth/versions?${params}`, { signal });
}

export interface Identity {
  username?: string;
  capabilities?: string[];
  quotas?: {
    maxOwned: number;
    maxRunning: number;
    maxMemoryMiB: number;
    maxTotalMemoryMiB: number;
    maxStorageMiB: number;
  };
  issuer: string;
  subject: string;
  role: string;
}

export async function getSession(): Promise<Identity | null> {
  const response = await fetch(`${API_BASE}/auth/session`, { cache: 'no-store' });
  if (response.status === 401) return null;
  if (!response.ok) throw new Error('Could not check your session.');
  return response.json();
}

export function signIn(username: string, password: string) {
  return request<Identity>('/auth/login', { method: 'POST', body: JSON.stringify({ username, password }) });
}

export function signOut() {
  return request<void>('/auth/logout', { method: 'POST' });
}

interface AccessList {
  owner: string;
  members: { username: string; role: string }[];
}

export function worldAccess(world: string, change?: { username: string; method: 'POST' | 'DELETE' }) {
  return request<AccessList>(`/servers/${encodeURIComponent(world)}/access`, change && {
    method: change.method, body: JSON.stringify({ username: change.username }),
  });
}

export interface AccountSummary {
  suspended?: boolean;
  pending?: boolean;
  linkExpires?: number;
  username: string;
  role: string;
  issuer: string;
}

export interface AccountDetails extends AccountSummary {
  editTag?: string;
  capabilities: string[] | null;
  quotas: NonNullable<Identity['quotas']>;
  minimumPasswordLength?: number;
  owned: string[];
  assigned: string[];
  usage: {
    owned: number;
    running: number | null;
    memoryMiB: number | null;
    storageBytes: number | null;
  } | null;
}

export function listAccounts(signal: AbortSignal) {
  return request<AccountSummary[]>('/accounts', { signal });
}

export async function getAccount(username: string | undefined, signal: AbortSignal): Promise<AccountDetails> {
  const response = await fetchAPI(username === undefined ? '/account' : `/accounts/${encodeURIComponent(username)}`, { signal });
  return { ...await response.json(), editTag: response.headers.get('ETag') ?? undefined };
}

export type AccountAction = 'role' | 'suspend' | 'reactivate';

export function updateAccount(account: AccountDetails, action: AccountAction, currentPassword: string, role?: string) {
  if (!account.editTag) throw new Error('Reopen the account before editing.');
  return request<void>(`/accounts/${encodeURIComponent(account.username)}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json', 'If-Match': account.editTag },
    body: JSON.stringify({ action, currentPassword, role }),
  });
}

export function changePassword(currentPassword: string, newPassword: string) {
  return request<void>('/account/password', {
    method: 'POST', body: JSON.stringify({ currentPassword, newPassword }),
  });
}

export type LinkAction = 'invite' | 'reissue' | 'reset' | 'revoke';

export function manageAccountLink(input: {
  action: LinkAction;
  username: string;
  role?: string;
  worlds?: string[];
  currentPassword: string;
}, editTag?: string) {
  if (input.action !== 'invite' && !editTag) throw new Error('Reopen the account before changing a link.');
  return request<{ token?: string; expires?: number }>('/account-links', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...(editTag && { 'If-Match': editTag }) },
    body: JSON.stringify(input),
  });
}

export interface LinkInfo extends AccountSummary {
  minimumPasswordLength: number;
}

export function inspectAccountLink(token: string, signal: AbortSignal) {
  return request<LinkInfo>('/auth/link/inspect', { method: 'POST', body: JSON.stringify({ token }), signal });
}

export function redeemAccountLink(token: string, password: string) {
  return request<void>('/auth/link/redeem', { method: 'POST', body: JSON.stringify({ token, password }) });
}

export interface AccessPreview {
  tag: string;
  accountTag: string;
  owned: string[];
  assigned: string[];
  available: string[];
  managed: string[];
  recipients: string[];
  hiddenOwned: number;
  hiddenAssigned: number;
}

export async function getAccountAccess(target: AccountDetails, signal: AbortSignal): Promise<AccessPreview> {
  const response = await fetchAPI(`/accounts/${encodeURIComponent(target.username)}/access`, { signal });
  const preview = await response.json();
  const tag = response.headers.get('ETag');
  if (!tag || !target.editTag || preview.accountTag !== target.editTag) {
    throw new Error('Account details changed. Close and reopen the account to continue.');
  }
  return { ...preview, tag };
}

export function changeAccountAccess(username: string, tag: string, currentPassword: string, change: {
  action: 'assign' | 'revoke' | 'transfer' | 'adopt' | 'delete';
  world?: string;
  disposition?: 'admin' | 'transfer';
  recipient?: string;
  confirmation?: string;
}) {
  const deleting = change.action === 'delete';
  return request<void>(`/accounts/${encodeURIComponent(username)}${deleting ? '' : '/access'}`, {
    method: deleting ? 'DELETE' : 'PATCH',
    headers: { 'Content-Type': 'application/json', 'If-Match': tag },
    body: JSON.stringify({ ...change, action: deleting ? undefined : change.action, currentPassword }),
  });
}
