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
