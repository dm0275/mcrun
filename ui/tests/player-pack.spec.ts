import { expect, test, type Page } from '@playwright/test';

async function openServer(page: Page, type = 'forge', version = 'forge-1.20.1') {
  await page.route('**/api/capabilities', (route) => route.fulfill({ json: { gameHost: 'play.lan' } }));
  await page.route('**/api/servers', (route) => route.fulfill({ json: [{
    worldName: 'alpine', status: 'stopped', gamePort: 25578, hasCompose: true,
    metadata: { worldName: 'alpine', type, version, port: '25578', importedMods: ['example.jar'],
      loaderVersion: '47.4.29', prismForgeVersion: '47.4.10' },
  }] }));
  await page.goto('/');
  await expect(page.getByText('play.lan:25578', { exact: true })).toBeVisible();
}

test('downloads a Prism ZIP and recovers from a failed download', async ({ page }) => {
  await openServer(page);
  await expect(page.getByText('Last detected Forge 47.4.29.')).toBeVisible();
  await expect(page.getByText('Original import requested Forge 47.4.10.')).toBeVisible();
  const download = page.getByRole('button', { name: 'Download Prism pack' });
  await page.route('**/api/servers/alpine/prism-pack', (route) =>
    route.fulfill({ contentType: 'application/zip', body: Buffer.from('PK') }));
  await page.route('**/api/servers/alpine/prism-pack', (route) =>
    route.fulfill({ status: 429, json: { error: 'Too many downloads' } }), { times: 1 });
  await download.click();
  await expect(page.getByRole('alert')).toHaveText('Too many downloads');
  const [file] = await Promise.all([page.waitForEvent('download'), download.click()]);
  expect(file.suggestedFilename()).toBe('alpine-prism.zip');
  expect(await file.failure()).toBeNull();
  await expect(page.getByRole('alert')).toHaveCount(0);
});

test('pack choices are independent of the server mod controls', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  await openServer(page);
  const pack = {
    updatedAt: '2026-12-10T02:03:04Z',
    mods: [
      { name: 'admin.jar', serverOnly: true, included: false },
      { name: 'maybe.jar', clientOptional: true, included: true },
      { name: 'example.jar', included: true },
    ],
  };
  await page.route('**/api/servers/alpine/prism-pack/mods', (route) => {
    if (route.request().method() === 'PATCH') {
      const body = route.request().postDataJSON();
      expect(body).toEqual({ expectedUpdatedAt: pack.updatedAt, excludedMods: ['admin.jar', 'maybe.jar'] });
      pack.mods[1].included = false;
    }
    return route.fulfill({ json: pack });
  });
  const choose = page.getByRole('button', { name: 'Choose pack mods' });
  await choose.click();
  const dialog = page.getByRole('dialog', { name: 'Choose pack mods' });
  await expect(dialog.getByLabel(/admin.jar/)).not.toBeChecked();
  await expect(dialog.getByLabel(/maybe.jar/)).toBeChecked();
  await dialog.getByRole('button', { name: 'Exclude suggested mods' }).click();
  await expect(dialog.getByText('1 of 3 included')).toBeVisible();
  await dialog.getByLabel('Filter pack mods').fill('example');
  await dialog.getByLabel('example.jar').uncheck();
  await dialog.getByLabel('example.jar').check();
  await dialog.getByRole('button', { name: 'Save pack settings' }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByText(/Player pack updated/)).toBeVisible();
  await page.getByRole('button', { name: 'Mods', exact: true }).click();
  await choose.click();
  await expect(dialog.getByLabel(/maybe.jar/)).not.toBeChecked();
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await page.getByRole('button', { name: 'Disable example.jar' }).click();
  await expect(choose).toBeDisabled();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(375);
});

test('unsupported server images do not offer a pack', async ({ page }) => {
  await openServer(page, 'forge', 'forge-1.19.2');
  await expect(page.getByRole('button', { name: 'Download Prism pack' })).toHaveCount(0);
});
