import fs from 'fs';
import path from 'path';
import { test, expect, tunnelHeaders } from '../fixtures/test';
import { askForCode, copy, dashboard, emailCode, enterCode, expectHome, newEmail, onboard, signInThroughDashboard, type Lang } from '../fixtures/dashboard';

function reasonText(lang: Lang, reason: string): string {
  const file = path.resolve(__dirname, '../../../internal/i18n/locales', `${lang}.toml`);
  const line = fs.readFileSync(file, 'utf-8').match(new RegExp(`^${reason} = "(.*)"$`, 'm'));
  if (!line) throw new Error(`${reason} is missing from ${lang}.toml`);
  return line[1].split('{')[0].trim();
}

for (const lang of ['en', 'ar'] as const) {
  test.describe(`in ${lang}`, () => {
    test.use({ locale: lang });

    test('a new merchant signs in with the emailed code and sets up their business', async ({ page }) => {
      await signInThroughDashboard(page, lang, newEmail('faisal'));
      await onboard(page, lang, lang === 'ar' ? 'فيصل القحطاني' : 'Faisal Al-Qahtani', lang === 'ar' ? 'متجر الرياض' : 'Riyadh Coffee');
      await expectHome(page, lang);
      await expect(page.getByText(lang === 'ar' ? 'متجر الرياض' : 'Riyadh Coffee').first()).toBeVisible();
    });

    test('a wrong code is refused and the right one still works', async ({ page }) => {
      const email = newEmail('turki');
      const box = await askForCode(page, lang, email);
      const code = await emailCode(box);
      const wrong = code === '000000' ? '111111' : '000000';
      await enterCode(page, lang, wrong);
      await expect(page.getByText(reasonText(lang, 'SIGN_IN_CODE_WRONG'))).toBeVisible();
      await expect(page.getByLabel(copy(lang)('sign_in_code_label'))).toHaveAttribute('aria-invalid', 'true');
      await enterCode(page, lang, code);
      await expect(page.getByRole('heading', { name: copy(lang)('welcome_title') })).toBeVisible();
    });
  });
}

test('setting up a business survives a lost answer without making a second one', async ({ page }) => {
  await signInThroughDashboard(page, 'en', newEmail('abdullah'));
  const keys: string[] = [];
  await page.route('**/fidraq.dashboard.workspace.v1.WorkspaceService/CreateOrganization', async (route) => {
    keys.push((route.request().postDataJSON() as { idempotencyKey: string }).idempotencyKey);
    if (keys.length > 1) return route.fallback();
    await route.fetch({ headers: { ...route.request().headers(), ...tunnelHeaders() } });
    await route.abort('connectionreset');
  });
  await page.route('**/fidraq.dashboard.workspace.v1.WorkspaceService/GetWorkspace', async (route) => {
    if (keys.length === 1) return route.abort('connectionreset');
    return route.fallback();
  });
  await onboard(page, 'en', 'Abdullah Al-Qahtani', 'Najd Dates');
  await expect(page.getByRole('alert')).toBeVisible();
  await page.getByRole('button', { name: copy('en')('welcome_create') }).click();
  await expectHome(page, 'en');
  expect(keys, 'the retry sends the same request key, so the server returns the first business').toHaveLength(2);
  expect(keys[1]).toBe(keys[0]);

  const workspace = await page.evaluate(async () => {
    const res = await fetch('/api/fidraq.dashboard.workspace.v1.WorkspaceService/GetWorkspace', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}' });
    return { status: res.status, body: (await res.json()) as { organizations?: unknown[] } };
  });
  expect(workspace.status, 'the dashboard answers who the user is').toBe(200);
  expect(workspace.body.organizations ?? [], 'the retry reuses the first request and makes no second business').toHaveLength(1);
});

test('signing out in one tab signs out the other', async ({ page, context }) => {
  await signInThroughDashboard(page, 'en', newEmail('khalid'));
  await onboard(page, 'en', 'Khalid Al-Otaibi', 'Khalid Perfumes');
  await expectHome(page, 'en');
  const other = await context.newPage();
  await other.goto(page.url());
  await expectHome(other, 'en');

  const t = copy('en');
  await page.getByRole('button', { name: /Khalid/ }).last().click();
  await page.getByRole('menuitem', { name: t('sign_out') }).click();
  await page.waitForURL('**/sign-in');
  await expect(page.getByRole('heading', { name: t('sign_in_title') })).toBeVisible();

  await other.bringToFront();
  await other.waitForURL('**/sign-in');
  await expect(other.getByRole('heading', { name: t('sign_in_title') }), 'switching back to the other tab shows it signed out').toBeVisible();
  expect(new URL(other.url()).origin).toBe(new URL(dashboard()).origin);
});
