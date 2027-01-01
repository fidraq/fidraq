import { defineConfig, devices } from '@playwright/test';

export default defineConfig({
  globalSetup: '../../khazina/tests/e2e/global-setup.ts',
  globalTeardown: '../../khazina/tests/e2e/global-teardown.ts',
  testDir: '.',
  testMatch: 'record.spec.ts',
  outputDir: '../.record',
  fullyParallel: false,
  workers: 1,
  retries: 0,
  timeout: 1500000,
  reporter: 'line',
  use: {
    baseURL: process.env.KHAZINA_TEST_BASE_URL || 'http://localhost:8080',
    timezoneId: 'Asia/Riyadh',
    screenshot: 'off',
    video: 'off',
    trace: 'off',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
});
