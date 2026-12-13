import { expect, test, type Page } from '@playwright/test';

async function openDashboard(page: Page, status = 'running') {
  await page.route('**/api/capabilities', (route) => route.fulfill({ json: { lanDiscovery: false } }));
  await page.route('**/api/servers', (route) => route.fulfill({ json: ['forge-world', 'other-world'].map((worldName) => ({
    worldName, path: '/data/' + worldName, hasCompose: true, status,
  })) }));
  await page.goto('/');
  await expect(page.getByRole('heading', { name: 'forge-world' })).toBeVisible();
  return page.getByRole('region', { name: 'Server logs' });
}

test('reads and copies the selected world’s logs with RCON disabled', async ({ page }) => {
  const text = '[Server thread/INFO] Started\n[WARN] Slow tick\n[main/ERROR] <b>test</b>';
  await page.route('**/api/servers/forge-world/logs?tail=*', (route) => {
    const tail = new URL(route.request().url()).searchParams.get('tail');
    return route.fulfill({ body: tail === '200' ? text : 'tail=' + tail, headers: { 'X-Logs-Truncated': 'true' } });
  });
  const logs = await openDashboard(page);
  await page.getByRole('button', { name: 'Logs', exact: true }).click();
  const output = logs.getByLabel('Log output');
  await expect(output).toHaveText(text);
  await expect(output.locator('b')).toHaveCount(0);
  for (const level of ['INFO', 'WARN', 'ERROR']) {
    await expect(output.locator('[data-level="' + level + '"]')).toHaveCount(1);
  }
  await expect(logs.getByText(/512 KiB/)).toBeVisible();
  await page.evaluate(() => {
    navigator.clipboard.writeText = async (text) => { document.body.dataset.copied = text; };
  });
  await logs.getByRole('button', { name: 'Copy logs' }).click();
  expect(await page.evaluate(() => document.body.dataset.copied)).toBe(text);
  const lines = logs.getByRole('combobox', { name: 'Log lines' });
  await expect(lines).toHaveValue('200');
  for (const tail of ['50', '100', '500', '1000']) {
    await lines.selectOption(tail);
    await expect(output).toHaveText('tail=' + tail);
  }
});

test('refreshes every five seconds only while following the visible world', async ({ page }) => {
  await page.clock.install();
  const reads: string[] = [];
  await page.route('**/api/servers/*/logs?tail=*', (route) => {
    const world = new URL(route.request().url()).pathname.split('/')[3];
    reads.push(world);
    return route.fulfill({ body: 'line\n'.repeat(100) + world + ' ' + reads.length });
  });
  const logs = await openDashboard(page);
  expect(reads).toHaveLength(0);
  const tab = page.getByRole('button', { name: 'Logs', exact: true });
  await tab.click();
  const output = logs.getByLabel('Log output');
  await expect(output).toContainText('forge-world');
  // React Strict Mode can cancel and restart the initial request on mount.
  const initial = reads.length;
  expect(await output.evaluate((el) => el.scrollTop)).toBeGreaterThan(0);
  await page.clock.fastForward(5100);
  await expect(output).toContainText('forge-world ' + (initial + 1));
  await output.evaluate((el) => { el.scrollTop = 0; });
  const jump = logs.getByRole('button', { name: /Jump to latest/ });
  await expect(jump).toBeVisible();
  await page.clock.fastForward(6000);
  expect(await output.evaluate((el) => el.scrollTop)).toBe(0);
  await jump.click();
  await expect(output).toContainText('forge-world ' + (initial + 2));
  await logs.getByRole('checkbox', { name: 'Auto-refresh' }).uncheck();
  await page.clock.fastForward(6000);
  await logs.getByRole('button', { name: 'Refresh logs' }).click();
  await expect(output).toContainText('forge-world ' + (initial + 3));
  await logs.getByRole('checkbox').check();
  await page.getByRole('button', { name: 'Overview' }).click();
  await page.clock.fastForward(6000);
  await page.getByRole('button', { name: /other-world/ }).click();
  await tab.click();
  await expect(output).toContainText('other-world');
  expect(reads.filter((world) => world === 'forge-world')).toHaveLength(initial + 3);
  await expect(output).not.toContainText('forge-world');
});

test('handles removed containers, empty output, and recoverable errors', async ({ page }) => {
  const logs = await openDashboard(page, 'stopped');
  const path = '**/api/servers/forge-world/logs?tail=200';
  await page.route(path, (route) => route.fulfill({ status: 204 }));
  await page.getByRole('button', { name: 'Logs', exact: true }).click();
  await expect(logs.getByText(/No container logs/)).toBeVisible();
  await expect(logs.getByRole('button', { name: 'Copy logs' })).toBeDisabled();
  await expect(logs.getByRole('checkbox')).toBeDisabled();
  const refresh = logs.getByRole('button', { name: 'Refresh logs' });
  await page.route(path, (route) => route.fulfill({ status: 503, json: { error: 'Docker unavailable' } }));
  await refresh.click();
  await expect(logs.getByRole('alert')).toHaveText('Docker unavailable');
  await page.route(path, (route) => route.fulfill({ body: '' }));
  await refresh.click();
  await expect(logs.getByText(/written any logs yet/)).toBeVisible();
  await expect(logs.getByRole('alert')).toHaveCount(0);
});

test('shows startup failure output from an exited container on a narrow screen', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 800 });
  const logs = await openDashboard(page, 'exited');
  await page.route('**/api/servers/forge-world/logs?tail=200', (route) =>
    route.fulfill({ body: '[ERROR] Startup failed\n' + 'x'.repeat(500) }));
  await page.getByRole('button', { name: 'Logs', exact: true }).click();
  await expect(logs.getByLabel('Log output')).toContainText('Startup failed');
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(375);
});
