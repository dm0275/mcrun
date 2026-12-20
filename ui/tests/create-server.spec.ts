import { expect, test, type Page } from '@playwright/test';

async function openDashboard(page: Page, status: number, body: Record<string, string>, lanDiscovery = false) {
  await page.route('**/api/capabilities', (route) => route.fulfill({ json: { lanDiscovery } }));
  await page.route('**/api/servers', (route) => (
    route.request().method() === 'POST'
      ? route.fulfill({ status, json: body })
      : route.fulfill({ json: [] })
  ));
  await page.goto('/');
}

async function fillCreateForm(page: Page) {
  await page.getByRole('button', { name: 'New server' }).click();
  const dialog = page.getByRole('dialog', { name: 'Create new server' });
  await dialog.getByLabel('World name').fill(' worldwar ');
  await dialog.getByRole('combobox', { name: /^Server type/ }).selectOption('forge');
  return dialog;
}

test('submits the Forge world and shows the creation result', async ({ page }) => {
  await openDashboard(page, 201, { worldName: 'worldwar', status: 'starting', type: 'forge' }, true);

  const dialog = await fillCreateForm(page);
  await expect(dialog.getByRole('checkbox', { name: 'Show in LAN Games' })).toBeChecked();
  const [createRequest] = await Promise.all([
    page.waitForRequest((request) => (
      new URL(request.url()).pathname === '/api/servers' && request.method() === 'POST'
    )),
    dialog.getByRole('button', { name: 'Create server' }).click(),
  ]);

  expect(createRequest.postDataJSON()).toMatchObject({
    worldName: 'worldwar',
    type: 'forge',
    showInLanGames: true,
  });
  await expect(page.getByText('worldwar is starting.')).toBeVisible();
  await expect(dialog).toBeHidden();
});

test('Prism uses only the selected save and keeps the server name independent', async ({ page }) => {
  await openDashboard(page, 201, { worldName: 'worldwar', status: 'starting' });
  await page.route('**/api/imports/prism', (route) => route.fulfill({ status: 201, json: {
    id: 'pack', minecraftVersion: '1.20.1', forgeVersion: '47.4.10', imageForgeVersion: '47.4.29',
    worlds: ['Creative', 'New World'], mods: ['core.jar'], mountDirs: [],
  } }));
  const dialog = await fillCreateForm(page);
  const seed = dialog.getByLabel('Seed (optional)');
  await seed.fill('123');
  await dialog.getByLabel('Import Prism Launcher ZIP').setInputFiles({
    name: 'pack.zip', mimeType: 'application/zip', buffer: Buffer.from('pack'),
  });
  const picker = dialog.getByRole('combobox', { name: 'Starting world' });
  await expect(dialog.getByText(/server image uses Forge 47\.4\.29/)).toBeVisible();
  await expect(picker.getByRole('option')).toHaveText([
    'Generate a new world', 'Import saved world — Creative', 'Import saved world — New World',
  ]);
  await expect(picker).toHaveValue('');
  await picker.selectOption('Creative');
  await expect(seed).toBeHidden();
  await picker.selectOption('');
  await expect(seed).toHaveValue('123');
  await picker.selectOption({ label: 'Import saved world — New World' });
  const [request] = await Promise.all([
    page.waitForRequest((r) => r.method() === 'POST' && r.url().endsWith('/api/servers')),
    dialog.getByRole('button', { name: 'Create server' }).click(),
  ]);
  expect(request.postDataJSON()).toMatchObject({
    worldName: 'worldwar', prismImportId: 'pack', prismWorld: 'New World', prismMods: ['core.jar'],
  });
  expect(request.postDataJSON()).not.toHaveProperty('seed');
});

test('removing a Prism ZIP clears the selection before importing a pack without saves', async ({ page }) => {
  await openDashboard(page, 201, { worldName: 'worldwar', status: 'starting' });
  const dialog = await fillCreateForm(page);
  const upload = dialog.getByLabel('Import Prism Launcher ZIP');
  const picker = dialog.getByRole('combobox', { name: 'Starting world' });
  await page.route('**/api/imports/prism/*', (route) => route.fulfill({ status: 204 }));
  await page.route('**/api/imports/prism', (route) => {
    const id = route.request().postData();
    return route.fulfill({ status: 201, json: {
      id, minecraftVersion: '1.20.1', forgeVersion: '47.3.6',
      worlds: id === 'first' ? ['Home'] : [], mods: ['core.jar'], mountDirs: [],
    } });
  });
  const zip = (id: string) => ({ name: id + '.zip', mimeType: 'application/zip', buffer: Buffer.from(id) });
  await upload.setInputFiles(zip('first'));
  await expect(dialog.getByText(/Couldn’t verify the local image/)).toBeVisible();
  await picker.selectOption('Home');
  await dialog.getByRole('button', { name: 'Remove ZIP' }).click();
  await upload.setInputFiles(zip('second'));
  await expect(dialog.getByRole('button', { name: 'Remove ZIP' })).toBeVisible();
  await expect(picker).toHaveCount(0);
  await dialog.getByLabel('Seed (optional)').fill('123');
  const [request] = await Promise.all([
    page.waitForRequest((r) => r.method() === 'POST' && r.url().endsWith('/api/servers')),
    dialog.getByRole('button', { name: 'Create server' }).click(),
  ]);
  expect(request.postDataJSON()).toMatchObject({ prismImportId: 'second', seed: '123' });
  expect(request.postDataJSON()).not.toHaveProperty('prismWorld');
});

test('shows a server creation error in the open form', async ({ page }) => {
  await openDashboard(page, 409, { error: 'Game port is already in use' });

  const dialog = await fillCreateForm(page);
  await expect(dialog.getByRole('checkbox', { name: 'Show in LAN Games' })).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Create server' }).click();
  await expect(dialog.getByText('Game port is already in use')).toBeVisible();
  await expect(dialog.getByLabel('World name')).toHaveValue(' worldwar ');
  await expect(dialog.getByLabel('Server type')).toHaveValue('forge');
});

test('turns off discovery for a running world from Settings', async ({ page }) => {
  await page.route('**/api/capabilities', (route) => route.fulfill({ json: { lanDiscovery: true } }));
  await page.route('**/api/servers', (route) => route.fulfill({ json: [{
    worldName: 'forge-world', path: '/data/forge-world', hasCompose: true, status: 'running',
    metadata: { worldName: 'forge-world', type: 'forge', version: 'forge-1.20.1', port: '25565' },
  }] }));
  await page.route('**/api/servers/forge-world/lan-discovery', (route) => route.fulfill({ json: { showInLanGames: false } }));
  await page.goto('/');
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  const toggle = page.getByRole('checkbox', { name: 'Show in LAN Games' });
  await expect(toggle).toBeChecked();
  const [request] = await Promise.all([
    page.waitForRequest((request) => request.url().endsWith('/lan-discovery') && request.method() === 'PATCH'),
    toggle.click(),
  ]);
  expect(request.postDataJSON()).toEqual({ showInLanGames: false });
  await expect(toggle).not.toBeChecked();
  await expect(page.getByRole('button', { name: 'Stop server' })).toBeVisible();
});
