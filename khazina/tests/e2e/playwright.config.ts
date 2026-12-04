import { defineConfig, devices } from '@playwright/test';

export default defineConfig({
  globalSetup: './global-setup.ts',
  globalTeardown: './global-teardown.ts',
  testDir: './specs',
  fullyParallel: false,
  forbidOnly: !!process.env.CI,
  timeout: 120000,
  reporter: 'html',
  use: {
    baseURL: process.env.KHAZINA_TEST_BASE_URL || 'http://localhost:8080',
    extraHTTPHeaders: {
      'bypass-tunnel-reminder': 'i guess we need this weird header :D'
    },
    timezoneId: 'Asia/Riyadh',

    screenshot: 'only-on-failure',
    video: 'retain-on-failure',
    trace: 'retain-on-failure',
  },

  retries: process.env.CI ? 2 : 0,

  projects: [
    {
      name: 'chromium',
      use: { ...devices['Desktop Chrome'] },
    },
  ],
});
