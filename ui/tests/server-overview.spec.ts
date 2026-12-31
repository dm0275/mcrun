import { expect, test, type Page } from './admin';

async function openOverview(page: Page, port?: number, host?: string) {
  await page.route('**/api/capabilities', (route) => route.fulfill({ json: { lanDiscovery: false, gameHost: host } }));
  await page.route('**/api/servers', (route) => route.fulfill({ json: [{
    worldName: 'forge-world', path: '/data/forge-world', hasCompose: true, status: 'running', gamePort: port,
  }] }));
  await page.goto('/');
  return page.getByRole('region', { name: 'Connect to this server' });
}

for (const { title, host, port, address } of [
  { title: 'uses the dashboard host and published game port', port: 25576, address: '127.0.0.1:25576' },
  { title: 'formats an explicit IPv6 game host', host: '2001:db8::20', port: 25577, address: '[2001:db8::20]:25577' },
]) {
  test(title, async ({ page }) => {
    await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
    const connection = await openOverview(page, port, host);
    await expect(connection.getByText(address, { exact: true })).toBeVisible();
    await expect(connection.getByText('Multiplayer → Add Server')).toBeVisible();
    await expect(connection.getByText('Direct Connection')).toBeVisible();
    await expect(connection.getByRole('textbox')).toHaveCount(0);
    const copy = connection.getByRole('button', { name: 'Copy server address' });
    await copy.click();
    await expect(copy).toHaveText('Copied');
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(address);
    await expect(copy).toHaveText('Copy');
  });
}

test('copies the selected address without the Clipboard API on HTTP', async ({ page }) => {
  await page.context().grantPermissions(['clipboard-read']);
  const connection = await openOverview(page, 25578);
  await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', { value: undefined, configurable: true }));
  const copy = connection.getByRole('button', { name: 'Copy server address' });
  await copy.click();
  await expect(copy).toHaveText('Copied');
  expect(await page.evaluate(() => {
    Reflect.deleteProperty(navigator, 'clipboard');
    return navigator.clipboard.readText();
  })).toBe('127.0.0.1:25578');
});

test('offers manual copying when the browser blocks clipboard access', async ({ page }) => {
  const connection = await openOverview(page, 25579);
  await page.evaluate(() => {
    navigator.clipboard.writeText = async () => { throw new Error('Permission denied'); };
  });
  const copy = connection.getByRole('button', { name: 'Copy server address' });
  await copy.click();
  await expect(connection.getByRole('alert')).toContainText('copy it manually');
  await expect(copy).toHaveText('Copy');
  await connection.getByText('127.0.0.1:25579').click();
  expect(await page.evaluate(() => window.getSelection()?.toString())).toBe('127.0.0.1:25579');
});

test('hides the copy action when the game port is unavailable', async ({ page }) => {
  const connection = await openOverview(page);
  await expect(connection.getByText('Game port unavailable.')).toBeVisible();
  await expect(connection.getByRole('button')).toHaveCount(0);
});

test('an expired admin session closes the workspace and clears world details', async ({ page }) => {
  await openOverview(page, 25578);
  await expect(page.getByRole('heading', { name: 'forge-world' })).toBeVisible();
  await page.route('**/api/servers', route => route.fulfill({ status: 401, json: { error: 'expired' } }));
  await page.getByRole('button', { name: 'Refresh', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Sign in' })).toBeVisible();
  await expect(page.getByText('forge-world')).toHaveCount(0);
});
