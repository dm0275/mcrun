import { expect, test, type Page } from './admin';

async function dashboard(page: Page) {
  const metadata = {
    type: 'forge', version: 'forge-1.20.1', worldName: 'test', updatedAt: '2026-02-05T02:01:00Z',
    importedMods: ['bundled.jar'],
    mods: [{ source: 'curseforge', name: 'Existing', fileName: 'existing.jar', curseforge: { projectId: 123 } }],
  };
  await page.route('**/api/capabilities', (r) => r.fulfill({ json: {} }));
  await page.route('**/api/servers', (r) => r.request().method() === 'GET'
    ? r.fulfill({ json: [{ worldName: 'test', status: 'running', hasCompose: true, metadata }] })
    : r.fulfill({ status: 201, json: { status: 'starting', worldName: 'new', type: 'forge' } }));
  await page.route('**/api/servers/test', (r) => {
    Object.assign(metadata, r.request().postDataJSON());
    return r.fulfill({ json: { metadata } });
  });
  await page.route('**/api/mods/modrinth/search?*', (r) => {
    const params = new URL(r.request().url()).searchParams;
    expect(params.get('loader')).toBe('forge');
    expect(params.get('gameVersion')).toBe('1.20.1');
    expect(params.get('q')).toBe('Jade');
    return r.fulfill({ json: [{ project_id: 'jade', title: 'Jade', description: 'Shows block information.' }] });
  });
  await page.route('**/api/mods/modrinth/versions?*', (r) => r.fulfill({ json: [
    { id: 'beta', version_number: '2.1', version_type: 'beta' },
    { id: 'release', version_number: '2.0', version_type: 'release' },
  ] }));
  await page.goto('/');
  await expect(page.getByRole('heading', { name: 'test' })).toBeVisible();
}

async function selectMod(page: Page) {
  await page.getByRole('button', { name: 'Add mods' }).click();
  const dialog = page.getByRole('dialog', { name: 'Add mods' });
  await expect(dialog.getByRole('button', { name: /CurseForge.*Deferred/ })).toBeDisabled();
  await dialog.getByRole('searchbox').fill('Jade');
  await dialog.getByRole('button', { name: 'Versions' }).click();
  await expect(dialog.getByRole('combobox')).toHaveValue('release');
  await dialog.getByRole('button', { name: 'Select', exact: true }).click();
  await expect(dialog.getByRole('button', { name: 'Selected' })).toBeDisabled();
  return dialog;
}

test('new server combines pinned Modrinth versions and multiple local files on submit', async ({ page }) => {
  await dashboard(page);
  await page.getByRole('button', { name: 'New server' }).click();
  const create = page.getByRole('dialog', { name: 'Create new server' });
  await expect(create.getByText(/CurseForge/)).toHaveCount(0);
  await expect(create.getByRole('button', { name: 'Add mods' })).toBeDisabled();
  await create.getByLabel('World name').fill('new');
  await create.getByLabel('Server type').selectOption('forge');
  const dialog = await selectMod(page);
  await dialog.getByRole('button', { name: 'Upload files' }).click();
  const files = dialog.getByLabel('Local JAR files');
  const file = (name: string) => ({ name, mimeType: 'application/java-archive', buffer: Buffer.from(name) });
  await files.setInputFiles([file('bad.txt')]);
  await expect(dialog.getByRole('alert')).toContainText('JAR');
  await files.setInputFiles([file('one.jar'), file('two.jar')]);
  await files.setInputFiles([file('ONE.jar')]);
  await expect(dialog.getByRole('alert')).toContainText('already selected');
  await dialog.getByRole('button', { name: 'Add 3 mods' }).click();
  await expect(create.getByText('Jade', { exact: true })).toBeVisible();
  const [req] = await Promise.all([
    page.waitForRequest((r) => r.method() === 'POST' && r.url().endsWith('/api/servers')),
    create.getByRole('button', { name: 'Create server' }).click(),
  ]);
  expect(req.headers()['content-type']).toContain('multipart/form-data');
  expect(req.headers()['x-mcrun-upload']).toBe('1');
  const body = req.postDataBuffer()!.toString();
  expect(body).toContain('"versionId":"release"');
  expect(body).toContain('"enableRcon":false');
  expect(body).not.toContain('"rconPassword"');
  expect(body).toContain('filename="one.jar"');
  expect(body).toContain('filename="two.jar"');
});

test('existing world edits mods in the dedicated tab and waits for restart', async ({ page }) => {
  await dashboard(page);
  await page.getByRole('button', { name: 'Edit server config' }).click();
  await expect(page.getByRole('tab', { name: 'Mods' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Cancel' }).click();
  await page.getByRole('button', { name: 'Mods', exact: true }).click();
  const dialog = await selectMod(page);
  await dialog.getByRole('button', { name: 'Add 1 mod' }).click();
  await page.getByRole('button', { name: 'Disable bundled.jar' }).click();
  await page.getByRole('button', { name: 'Disable Existing' }).click();
  const [req] = await Promise.all([
    page.waitForRequest((r) => r.method() === 'PATCH'),
    page.getByRole('button', { name: 'Save changes' }).click(),
  ]);
  expect(req.postDataJSON()).toMatchObject({
    expectedUpdatedAt: '2026-02-05T02:01:00Z',
    mods: [{ source: 'curseforge', disabled: true }, { source: 'modrinth', modrinth: { versionId: 'release' } }],
    disabledPrismMods: ['bundled.jar'],
  });
  await expect(page.getByRole('button', { name: 'Restart now' })).toBeVisible();
  await page.getByRole('button', { name: 'Later' }).click();
  await page.getByRole('button', { name: 'Remove Existing' }).click();
  await page.getByRole('button', { name: 'Discard changes' }).click();
  await expect(page.getByRole('button', { name: 'Enable Existing' })).toBeVisible();
});

test('local drop keeps the draft after a failed save on mobile', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  await dashboard(page);
  await page.route('**/api/servers/test', (r) => r.fulfill({ status: 422, json: { error: 'Invalid JAR' } }));
  await page.getByRole('button', { name: 'Mods', exact: true }).click();
  await page.getByRole('button', { name: 'Add mods' }).click();
  await page.getByRole('button', { name: 'Upload files' }).click();
  await page.getByText('Drop JAR files here').evaluate((el) => {
    const dataTransfer = new DataTransfer();
    dataTransfer.items.add(new File(['invalid'], 'custom.jar'));
    el.dispatchEvent(new DragEvent('drop', { bubbles: true, dataTransfer }));
  });
  await page.getByRole('button', { name: 'Add 1 mod' }).click();
  await page.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByRole('alert')).toContainText('Invalid JAR');
  await expect(page.getByText('custom.jar', { exact: true })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(375);
});
