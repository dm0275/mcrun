import { test as base } from '@playwright/test';
export { expect, type Page } from '@playwright/test';

export const test = base.extend({
  page: async ({ page }, use) => {
    await page.route('**/api/auth/session', route => route.fulfill({
      json: { issuer: 'local', subject: 'tester', role: 'admin' },
    }));
    await use(page);
  },
});
