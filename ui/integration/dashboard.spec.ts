import { expect, test } from '@playwright/test';

test('the production dashboard creates, refreshes and deletes a saved world through Go', async ({ page }) => {
  await page.goto('/');
  const login = page.getByRole('button', { name: 'Sign in' });
  await expect(login).toBeVisible();
  await expect(page.getByRole('button', { name: 'New server' })).toHaveCount(0);
  await page.getByLabel('Username', { exact: true }).fill('tester');
  await page.getByLabel('Password', { exact: true }).fill('wrong password');
  await login.click();
  await expect(page.getByRole('alert')).toContainText('incorrect username or password');
  await page.getByLabel('Password', { exact: true }).fill('temporary-test-password');
  await login.click();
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
  await page.getByRole('button', { name: 'Sign out' }).click();
  await expect(login).toBeVisible();
  await page.reload();
  await expect(login).toBeVisible();
  expect((await page.request.get('/servers')).status()).toBe(401);
});

test('a creator shares a world with an operator and a player', async ({ page }) => {
  await page.goto('/');
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  const login = async (name: string) => {
    await page.getByLabel('Username', { exact: true }).fill(name);
    await page.getByLabel('Password', { exact: true }).fill('temporary-test-password');
    await button('Sign in').click();
    await expect(button('Sign out')).toBeVisible();
  };
  await login('creator');
  await button('New server').click();
  await expect(page.getByText(/Account limits/)).toBeVisible();
  await page.getByLabel('World name').fill('sample');
  await page.getByLabel('Enable RCON').check();
  await expect(page.getByLabel('RCON password')).toHaveAttribute('placeholder', 'Generate automatically');
  await button('Create server').click();
  await button('Edit server config').click();
  await expect(page.getByLabel('RCON password')).toHaveValue('');
  await page.getByRole('dialog').getByRole('button', { name: 'Close', exact: true }).click();
  await button('Access').click();
  for (const user of ['operator', 'player']) {
    await page.getByLabel('Account username').fill(user);
    await button('Grant access').click();
    await expect(button(`Remove ${user}`)).toBeVisible();
  }
  await button('Sign out').click();
  await login('player');
  await expect(page.getByRole('heading', { name: 'sample' })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Connect to this server' })).toBeVisible();
  for (const name of ['New server', 'Stop server', 'Edit server config', 'Console', 'Logs', 'Access']) {
    await expect(button(name)).toHaveCount(0);
  }
  await button('Sign out').click();
  await login('operator');
  await expect(button('Stop server')).toBeVisible();
  await expect(button('Logs')).toBeVisible();
  await expect(button('Access')).toHaveCount(0);
  await page.getByLabel('More server actions').click();
  await expect(button('Delete server')).toHaveCount(0);
  await button('Sign out').click();
  await login('creator');
  await button('Access').click();
  await button('Remove player').click();
  await expect(button('Remove player')).toHaveCount(0);
  await button('Sign out').click();
  await login('player');
  await expect(page.getByRole('heading', { name: 'No assigned servers' })).toBeVisible();
  await button('Sign out').click();
  await login('creator');
  await page.getByLabel('More server actions').click();
  await button('Delete server').click();
  await page.getByRole('button', { name: 'Delete forever' }).click();
  await expect(page.getByRole('heading', { name: 'No servers yet' })).toBeVisible();
});

test('admins inspect local accounts and users change only their own password', async ({ page }) => {
  await page.goto('/');
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  const login = async (name: string, password: string) => {
    await page.getByLabel('Username', { exact: true }).fill(name);
    await page.getByLabel('Password', { exact: true }).fill(password);
    await button('Sign in').click();
    await expect(button('My account')).toBeVisible();
  };
  await login('tester', 'temporary-test-password');
  await button('Users').click();
  await page.getByLabel('Search users').fill('cre');
  const creator = page.getByRole('button', { name: /creator creator Local/i });
  await expect(creator).toBeVisible();
  await page.getByRole('combobox', { name: 'Role' }).selectOption('player');
  await expect(page.getByText('No matching users.')).toBeVisible();
  await page.getByRole('combobox', { name: 'Role' }).selectOption('creator');
  await creator.click();
  const profile = page.getByRole('dialog', { name: 'Account details' });
  await expect(profile.getByText('0 / 3', { exact: true })).toBeVisible();
  await expect(profile.getByText(/Share, Delete/)).toBeVisible();
  await expect(button('Change password')).toHaveCount(0);
  await button('Close').click();
  await button('Back to servers').click();
  await button('Sign out').click();

  await page.setViewportSize({ width: 375, height: 667 });
  await login('player', 'temporary-test-password');
  await expect(button('Users')).toHaveCount(0);
  await button('My account').click();
  await expect(page.getByRole('dialog').getByText('player · Local')).toBeVisible();
  await expect(page.getByRole('dialog').getByText('View, Download packs')).toBeVisible();
  await button('Change password').click();
  await page.getByLabel('Current password').fill('wrong');
  await page.getByLabel('New password', { exact: true }).fill('new-test-password');
  await page.getByLabel('Confirm new password').fill('different');
  await button('Save password').click();
  await expect(page.getByRole('alert')).toContainText('do not match');
  await page.getByLabel('Confirm new password').fill('new-test-password');
  await button('Save password').click();
  await expect(page.getByRole('alert')).toContainText('incorrect current password');
  await page.getByLabel('Current password').fill('temporary-test-password');
  await button('Save password').click();
  await expect(page.getByText('Password changed. Sign in with your new password.')).toBeVisible();
  await expect(button('Users')).toHaveCount(0);
  await login('player', 'new-test-password');
  await expect(button('Users')).toHaveCount(0);
});

test('admin invites a player, replaces and revokes links, then resets the active account', async ({ page, browser }) => {
  await page.goto('/');
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  const password = 'temporary-test-password';
  await page.getByLabel('Username', { exact: true }).fill('tester');
  await page.getByLabel('Password', { exact: true }).fill(password);
  await button('Sign in').click();
  await button('New server').click();
  await page.getByLabel('World name').fill('sample');
  await button('Create server').click();
  await expect(page.getByRole('heading', { name: 'sample' })).toBeVisible();
  await button('Users').click();
  await button('Create user').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Username', { exact: true }).fill('new-user');
  await expect(dialog.getByRole('option', { name: 'Admin' })).toHaveCount(0);
  await dialog.getByRole('checkbox', { name: 'sample' }).check();
  await dialog.getByLabel('Your administrator password').fill(password);
  await button('Create invitation').click();
  const readLink = async () => {
    await expect(button('Copy link')).toBeVisible();
    const url = await dialog.locator('code').innerText();
    expect(url.startsWith(new URL(page.url()).origin + '/#account=')).toBeTruthy();
    await button('Close').click();
    return url;
  };
  const first = await readLink();
  const user = page.getByRole('button', { name: /new-user/ });
  await expect(user).toContainText('Pending activation');
  const manage = async (action: string) => {
    await user.click();
    await button(action).click();
    await dialog.getByLabel('Your administrator password').fill(password);
    await button(action).click();
  };
  await manage('Revoke link');
  await expect(dialog.getByRole('status')).toContainText('no longer be used');
  await button('Close').click();
  await expect(user).toContainText('Invitation revoked');
  await manage('Reissue invitation');
  const invite = await readLink();

  const guest = await browser.newPage({ viewport: { width: 375, height: 667 } });
  const visits: string[] = [];
  guest.on('request', request => visits.push(request.url()));
  await guest.goto(first);
  await expect(guest.getByRole('alert')).toContainText('invalid');
  const setPassword = async (url: string, heading: string, next: string) => {
    await guest.goto(url);
    await expect(guest.getByRole('heading', { name: heading })).toBeVisible();
    expect(new URL(guest.url()).hash).toBe('');
    await guest.getByLabel('New password', { exact: true }).fill(next);
    await guest.getByLabel('Confirm new password').fill(next);
    await guest.getByRole('button', { name: 'Set password' }).click();
    await expect(guest.getByRole('status')).toContainText('Password saved');
    await guest.getByRole('button', { name: 'Return to dashboard' }).click();
  };
  await setPassword(invite, 'Activate account', 'initial-user-password');
  const login = async (pass: string) => {
    await guest.getByLabel('Username', { exact: true }).fill('new-user');
    await guest.getByLabel('Password', { exact: true }).fill(pass);
    await guest.getByRole('button', { name: 'Sign in' }).click();
    await expect(guest.getByRole('button', { name: 'My account' })).toBeVisible();
    await expect(guest.getByRole('heading', { name: 'sample' })).toBeVisible();
    await expect(guest.getByRole('button', { name: 'Stop server' })).toHaveCount(0);
  };
  await login('initial-user-password');
  await button('Back to servers').click();
  await button('Users').click();
  await expect(user).toContainText('Active');
  await manage('Create reset link');
  const reset = await readLink();
  await setPassword(reset, 'Reset password', 'replacement-user-password');
  await login('replacement-user-password');
  await guest.goto(reset);
  await expect(guest.getByRole('alert')).toContainText('invalid');
  for (const link of [first, invite, reset]) {
    expect(visits.some(url => url.includes(link.split('#account=')[1]))).toBeFalsy();
  }
  await guest.close();
  await button('Back to servers').click();
  await page.getByLabel('More server actions').click();
  await button('Delete server').click();
  await page.getByRole('button', { name: 'Delete forever' }).click();
  await expect(page.getByRole('heading', { name: 'No servers yet' })).toBeVisible();
});

test('an admin changes a role, suspends access and reactivates the same user', async ({ page, browser, baseURL }) => {
  const guest = await browser.newPage({ baseURL });
  const password = 'temporary-test-password';
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  const dialog = page.getByRole('dialog');
  const row = page.getByRole('button', { name: /^operator / });
  const signIn = async () => {
    await guest.goto('/');
    await guest.getByLabel('Username', { exact: true }).fill('operator');
    await guest.getByLabel('Password', { exact: true }).fill(password);
    await guest.getByRole('button', { name: 'Sign in' }).click();
  };
  const confirm = async (action: string) => {
    await dialog.getByLabel('Your administrator password').fill(password);
    await button(action).click();
    await expect(dialog.getByRole('status')).toBeVisible();
    await button('Close').click();
  };

  await signIn();
  await expect(guest.getByRole('button', { name: 'My account' })).toContainText('operator · operator');
  await expect(guest.getByRole('button', { name: 'Users' })).toHaveCount(0);
  await page.goto('/');
  await page.getByLabel('Username', { exact: true }).fill('tester');
  await page.getByLabel('Password', { exact: true }).fill(password);
  await button('Sign in').click();
  await button('Users').click();
  await page.getByRole('button', { name: /^tester / }).click();
  await expect(dialog.getByRole('heading', { name: 'tester' })).toBeVisible();
  await expect(button('Change role')).toHaveCount(0);
  await expect(button('Suspend account')).toHaveCount(0);
  await button('Close').click();

  await row.click();
  await button('Change role').click();
  await expect(dialog.getByRole('option', { name: 'Admin' })).toHaveCount(0);
  await expect(button('Save role')).toBeDisabled();
  await dialog.getByRole('combobox', { name: 'New role' }).selectOption('creator');
  await dialog.getByLabel('Your administrator password').fill('wrong-password');
  await button('Save role').click();
  await expect(dialog.getByRole('alert')).toContainText('incorrect current password');
  await confirm('Save role');
  await expect(row).toContainText('creator');
  expect((await guest.request.get('/api/auth/session')).status()).toBe(401);
  await signIn();
  await expect(guest.getByRole('button', { name: 'New server' })).toBeVisible();

  await page.setViewportSize({ width: 375, height: 667 });
  await row.click();
  await button('Suspend account').click();
  await expect(dialog.getByText(/Running servers/)).toBeVisible();
  await confirm('Suspend account');
  await page.getByRole('combobox', { name: 'Status' }).selectOption('suspended');
  await expect(row).toContainText('Suspended');
  expect((await guest.request.get('/api/servers')).status()).toBe(401);
  await signIn();
  await expect(guest.getByRole('alert')).toContainText('incorrect username or password');

  await row.click();
  await expect(button('Reactivate account')).toBeVisible();
  await expect(button('Create reset link')).toHaveCount(0);
  await button('Change role').click();
  await dialog.getByRole('combobox', { name: 'New role' }).selectOption('operator');
  await confirm('Save role');
  await expect(row).toContainText('Suspended');
  await row.click();
  await button('Reactivate account').click();
  await confirm('Reactivate account');
  await expect(row).toHaveCount(0);
  await page.getByRole('combobox', { name: 'Status' }).selectOption('active');
  await expect(row).toContainText('Active');
  await signIn();
  await expect(guest.getByRole('button', { name: 'My account' })).toContainText('operator · operator');
  await expect(guest.getByRole('button', { name: 'New server' })).toHaveCount(0);
  await guest.close();
});

test('an admin manages assignments, transfers ownership and deletes an owner without stopping the server', async ({ page, browser, baseURL }) => {
  const password = 'temporary-test-password';
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  const dialog = page.getByRole('dialog');
  const retiring = page.getByRole('button', { name: /^retiring / });
  const creator = page.getByRole('button', { name: /^creator / });
  const confirm = async (action: string, result: string) => {
    await dialog.getByLabel('Your administrator password').fill(password);
    await button(action).click();
    await expect(dialog.getByRole('status')).toContainText(result);
    await button('Close').click();
  };
  const guest = await browser.newPage({ baseURL });
  await guest.goto('/');
  await guest.getByLabel('Username', { exact: true }).fill('retiring');
  await guest.getByLabel('Password', { exact: true }).fill(password);
  await guest.getByRole('button', { name: 'Sign in' }).click();
  await expect(guest.getByRole('button', { name: 'My account' })).toBeVisible();

  await page.goto('/');
  await page.getByLabel('Username', { exact: true }).fill('tester');
  await page.getByLabel('Password', { exact: true }).fill(password);
  await button('Sign in').click();
  await button('New server').click();
  await dialog.getByLabel('World name').fill('sample');
  await dialog.getByLabel('Game port').fill('25565');
  await dialog.getByRole('button', { name: 'Create server' }).click();
  await expect(button('Stop server')).toBeVisible();
  await button('Users').click();
  await page.getByRole('button', { name: /^tester / }).click();
  await expect(dialog.getByRole('heading', { name: 'tester' })).toBeVisible();
  for (const label of ['Manage assignments', 'Transfer ownership', 'Delete account']) {
    await expect(button(label)).toHaveCount(0);
  }
  await button('Close').click();

  for (const [action, message] of [['Assign server', 'assigned to'], ['Remove assignment', 'removed from']]) {
    await retiring.click();
    await button('Manage assignments').click();
    await dialog.getByRole('combobox', { name: 'Server', exact: true }).selectOption('sample');
    await confirm(action, `sample ${message} retiring`);
    const list = await guest.request.get('/api/servers');
    expect((await list.text()).includes('sample')).toBe(action === 'Assign server');
  }
  await creator.click();
  await button('Transfer ownership').click();
  await dialog.getByRole('combobox', { name: 'Server', exact: true }).selectOption('sample');
  await confirm('Transfer ownership', 'creator control');
  await creator.click();
  await button('Transfer ownership').click();
  await dialog.getByRole('combobox', { name: 'Server', exact: true }).selectOption('sample');
  await dialog.getByRole('combobox', { name: 'New owner', exact: true }).selectOption({ label: 'retiring' });
  await confirm('Transfer ownership', 'retiring control');
  expect((await (await guest.request.get('/api/account')).json()).owned).toEqual(['sample']);

  await page.setViewportSize({ width: 375, height: 667 });
  await retiring.click();
  await button('Delete account').click();
  await expect(dialog.getByText('sample', { exact: true })).toBeVisible();
  await dialog.getByRole('combobox', { name: 'New owner for all owned servers', exact: true }).selectOption({ label: 'creator' });
  await dialog.getByLabel('Type retiring to confirm deletion').fill('wrong');
  await expect(button('Delete account')).toBeDisabled();
  await dialog.getByLabel('Type retiring to confirm deletion').fill('retiring');
  const profileRequests: string[] = [];
  page.on('request', request => {
    if (request.method() === 'GET' && request.url().endsWith('/accounts/retiring')) profileRequests.push(request.url());
  });
  await confirm('Delete account', 'Deleted retiring');
  await expect(retiring).toHaveCount(0);
  expect(profileRequests).toEqual([]);
  expect((await guest.request.get('/api/servers')).status()).toBe(401);
  await guest.close();
  await creator.click();
  await expect(dialog.getByText('sample', { exact: true })).toBeVisible();
  await button('Close').click();
  await page.setViewportSize({ width: 1280, height: 800 });
  await button('Back to servers').click();
  await expect(button('Stop server')).toBeVisible();
  await page.getByLabel('More server actions').click();
  await button('Delete server').click();
  await page.getByRole('button', { name: 'Delete forever' }).click();
  await expect(page.getByRole('heading', { name: 'No servers yet' })).toBeVisible();
});

test('a stale administrator tab cannot replace a newer password reset link', async ({ page }) => {
  const password = 'temporary-test-password';
  await page.goto('/');
  await page.getByLabel('Username', { exact: true }).fill('tester');
  await page.getByLabel('Password', { exact: true }).fill(password);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.getByRole('button', { name: 'Users' })).toBeVisible();

  const second = await page.context().newPage();
  await second.goto('/');
  for (const tab of [page, second]) {
    await tab.getByRole('button', { name: 'Users' }).click();
    await tab.getByRole('button', { name: /^operator / }).click();
    await tab.getByRole('button', { name: 'Create reset link' }).click();
    await tab.getByLabel('Your administrator password').fill(password);
  }

  await second.getByRole('button', { name: 'Create reset link' }).click();
  await expect(second.getByRole('button', { name: 'Copy link' })).toBeVisible();
  await page.getByRole('button', { name: 'Create reset link' }).click();
  await expect(page.getByRole('alert')).toContainText('Reopen');
  await expect(page.getByRole('button', { name: 'Copy link' })).toHaveCount(0);

  await second.getByRole('button', { name: 'Close', exact: true }).click();
  await second.getByRole('button', { name: /^operator / }).click();
  await second.getByRole('button', { name: 'Revoke link' }).click();
  await second.getByLabel('Your administrator password').fill(password);
  await second.getByRole('button', { name: 'Revoke link' }).click();
  await expect(second.getByRole('dialog').getByRole('status')).toContainText('no longer be used');
  await second.close();
});
