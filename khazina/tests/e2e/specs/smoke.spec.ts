import { test, expect } from '@playwright/test';

test('khazina serves on a database migrated by its own step', async ({ request }) => {
  const health = await request.get('/health');
  expect(health.status()).toBe(200);

  const login = await request.post('/fidraq.dashboard.auth.v1.AuthService/InitiateAuth', {
    data: { email: 'e2e@example.com' },
  });
  expect(login.status()).toBe(200);
});
