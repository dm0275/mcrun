import { defineConfig } from '@playwright/test';

const baseURL = process.env.MCRUN_TEST_URL;
if (!baseURL || !/^http:\/\/127\.0\.0\.1:\d+$/.test(baseURL)) {
  throw new Error('Run npm run test:integration to start the isolated Go server');
}

export default defineConfig({
  testDir: './integration',
  outputDir: '../build/playwright-integration',
  use: { baseURL },
});
