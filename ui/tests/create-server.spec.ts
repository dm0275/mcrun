import { expect, test, type Page } from '@playwright/test';

async function openDashboard(page: Page, status: number, body: Record<string, string>) {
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
  await openDashboard(page, 201, { worldName: 'worldwar', status: 'created' });

  const dialog = await fillCreateForm(page);
  const [createRequest] = await Promise.all([
    page.waitForRequest((request) => (
      new URL(request.url()).pathname === '/api/servers' && request.method() === 'POST'
    )),
    dialog.getByRole('button', { name: 'Create server' }).click(),
  ]);

  expect(createRequest.postDataJSON()).toMatchObject({
    worldName: 'worldwar',
    type: 'forge',
  });
  await expect(page.getByText('worldwar is created.')).toBeVisible();
  await expect(dialog).toBeHidden();
});

test('shows a server creation error in the open form', async ({ page }) => {
  await openDashboard(page, 409, { error: 'Game port is already in use' });

  const dialog = await fillCreateForm(page);
  await dialog.getByRole('button', { name: 'Create server' }).click();
  await expect(dialog.getByText('Game port is already in use')).toBeVisible();
});
