import { defineConfig, devices } from '@playwright/test';

const alone = ['**/speed.spec.ts', '**/webhooks.spec.ts'];

export default defineConfig({
  globalSetup: './global-setup.ts',
  globalTeardown: './global-teardown.ts',
  testDir: './specs',
  workers: 4,
  forbidOnly: !!process.env.CI,
  timeout: 120000,
  reporter: 'html',
  use: {
    baseURL: process.env.KHAZINA_TEST_BASE_URL || 'http://localhost:8080',
    timezoneId: 'Asia/Riyadh',

    screenshot: 'only-on-failure',
    video: process.env.CI ? 'off' : 'retain-on-failure',
    trace: process.env.CI ? 'off' : 'retain-on-failure',
  },

  retries: 0,

  projects: [
    {
      name: 'chromium',
      use: { ...devices['Desktop Chrome'] },
      testIgnore: alone,
      fullyParallel: true,
    },
    {
      name: 'alone',
      use: { ...devices['Desktop Chrome'] },
      testMatch: alone,
      dependencies: ['chromium'],
      workers: 1,
    },
  ],
});
