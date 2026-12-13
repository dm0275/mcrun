import { expect, test } from '@playwright/test';

for (const { title, host, port, address } of [
  { title: 'uses the dashboard host and published game port', port: 25576, address: '127.0.0.1:25576' },
  { title: 'formats an explicit IPv6 game host', host: '2001:db8::20', port: 25577, address: '[2001:db8::20]:25577' },
  { title: 'shows when the game port is unavailable' },
]) {
  test(title, async ({ page }) => {
    await page.route('**/api/capabilities', (route) => route.fulfill({ json: { lanDiscovery: false, gameHost: host } }));
    await page.route('**/api/servers', (route) => route.fulfill({ json: [{
      worldName: 'forge-world', path: '/data/forge-world', hasCompose: true, status: 'running', gamePort: port,
    }] }));
    await page.goto('/');

    const connection = page.getByRole('region', { name: 'Connect to this server' });
    if (address) {
      const field = connection.getByRole('textbox', { name: 'Server address' });
      await expect(field).toHaveValue(address);
      await field.click();
      expect(await field.evaluate((input: HTMLInputElement) => input.value.slice(input.selectionStart!, input.selectionEnd!)))
        .toBe(address);
    } else {
      await expect(connection.getByText('Game port unavailable.')).toBeVisible();
    }
  });
}
