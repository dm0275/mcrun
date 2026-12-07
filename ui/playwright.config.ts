import { defineConfig } from '@playwright/test';

const host = '127.0.0.1';
const port = 5174;
const baseURL = `http://${host}:${port}`;

export default defineConfig({
  testDir: './tests',
  outputDir: '../build/playwright',
  use: { baseURL },
  webServer: {
    command: `npm run dev -- --host ${host} --port ${port} --strictPort`,
    url: baseURL,
  },
});
