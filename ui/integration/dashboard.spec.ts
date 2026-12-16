import { expect, test } from '@playwright/test';

test('the production dashboard creates, refreshes and deletes a saved world through Go', async ({ page }) => {
  await page.goto('/');
  await expect(page.getByRole('heading', { name: 'No servers yet' })).toBeVisible();
  const servers = page.getByRole('navigation', { name: 'Server list' }).getByRole('button');
  const dialog = page.getByRole('dialog', { name: 'Create new server' });
  const submit = dialog.getByRole('button', { name: 'Create server' });

  await page.getByRole('button', { name: 'New server' }).click();
  await dialog.getByLabel('World name').fill(' sample ');
  await dialog.getByLabel('Game port').fill('25565');
  await submit.click();
  await expect(page.getByText('sample is starting.', { exact: true })).toBeVisible();
  // A successful mutation must refresh the cached inventory before a reload.
  await expect(servers).toHaveCount(1);
  await expect(servers.first()).toContainText('sample');
  await expect(page.getByRole('button', { name: 'Stop server' })).toBeVisible();

  await page.reload();
  await expect(page.getByRole('heading', { name: 'sample', exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'New server' }).click();
  await dialog.getByLabel('World name').fill('rejected');
  await dialog.getByLabel('Game port').fill('25565');
  await submit.click();
  await expect(dialog.getByText(/game port 25565 is reserved by server sample/i)).toBeVisible();
  await expect(dialog.getByLabel('World name')).toHaveValue('rejected');
  await expect(dialog.getByLabel('Game port')).toHaveValue('25565');
  await dialog.getByRole('button', { name: 'Close', exact: true }).click();
  await page.reload();
  await expect(servers).toHaveCount(1);
  await expect(servers.first()).toContainText('sample');

  await page.getByRole('button', { name: 'Stop server' }).click();
  await page.getByRole('button', { name: 'Start server' }).click();
  await expect(page.getByRole('button', { name: 'Stop server' })).toBeVisible();
  await page.getByLabel('More server actions').click();
  await page.getByRole('button', { name: 'Delete server' }).click();
  await page.getByRole('button', { name: 'Delete forever' }).click();
  await expect(page.getByRole('heading', { name: 'No servers yet' })).toBeVisible();
  await expect(servers).toHaveCount(0);
});
