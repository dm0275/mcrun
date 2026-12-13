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
  curseForgeMods?: string[];
  prismImportId?: string;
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
      'Content-Type': 'application/json',
    },
    ...init,
  });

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

export function createServer(payload: CreateServerPayload) {
  const body = {
    worldName: payload.worldName,
    type: payload.type,
    version: payload.version,
    maxMemory: payload.maxMemory,
    minMemory: payload.minMemory,
    port: payload.port,
    seed: payload.seed,
    mods: payload.curseForgeMods?.map((specifier) => ({
      source: 'curseforge',
      curseforge: parseModSpecifier(specifier),
    })),
    prismImportId: payload.prismImportId,
    prismMods: payload.prismMods,
    prismMountDirs: payload.prismMountDirs,
    showInLanGames: payload.showInLanGames,
    enableRcon: payload.enableRcon,
    rconPort: payload.rconPort,
    rconPassword: payload.rconPassword,
  };
  return request<{ status: string; worldName: string; warning?: string }>(`/servers`, {
    method: 'POST',
    body: JSON.stringify(body),
  });
}

export interface PrismImport {
  id: string;
  minecraftVersion: string;
  forgeVersion: string;
  imageForgeVersion?: string;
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
  worldName: string;
  path: string;
  hasCompose: boolean;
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
  enableRcon?: boolean;
  rconPort?: string;
  rconPassword?: string;
  createdAt: string;
  updatedAt: string;
}

export interface ModSpec {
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
  worldName: string;
  maxMemory?: string;
  minMemory?: string;
  curseForgeMods?: string[];
  disabledPrismMods?: string[];
  enableRcon?: boolean;
  rconPort?: string;
  rconPassword?: string;
}

export function updateServer(payload: UpdateServerPayload) {
  const body: any = {};
  if (payload.maxMemory !== undefined) {
    body.maxMemory = payload.maxMemory;
  }
  if (payload.minMemory !== undefined) {
    body.minMemory = payload.minMemory;
  }
  if (payload.curseForgeMods) {
    body.mods = payload.curseForgeMods.map((specifier) => ({
      source: 'curseforge',
      curseforge: parseModSpecifier(specifier),
    }));
  }
  if (payload.disabledPrismMods !== undefined) {
    body.disabledPrismMods = payload.disabledPrismMods;
  }
  if (payload.enableRcon !== undefined) {
    body.enableRcon = payload.enableRcon;
  }
  if (payload.rconPort !== undefined) {
    body.rconPort = payload.rconPort;
  }
  if (payload.rconPassword !== undefined) {
    body.rconPassword = payload.rconPassword;
  }

  return request<{ status: string; worldName: string }>(
    `/servers/${encodeURIComponent(payload.worldName)}`,
    {
      method: 'PATCH',
      body: JSON.stringify(body),
    },
  );
}

export function sendRconCommand(worldName: string, command: string) {
  return request<{ response: string }>(`/servers/${encodeURIComponent(worldName)}/rcon`, {
    method: 'POST',
    body: JSON.stringify({ command }),
  });
}

function parseModSpecifier(spec: string) {
  const [projectAndFile, version] = spec.split('@');
  const [projectIdStr, fileIdStr] = projectAndFile.split(':');
  return {
    projectId: Number(projectIdStr.trim()),
    fileId: fileIdStr ? Number(fileIdStr.trim()) : undefined,
    gameVersion: version?.trim() ?? '',
  };
}
