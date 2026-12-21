import { expect, type Page } from '@playwright/test';
import en from '../../../../diwan/messages/en.json' with { type: 'json' };
import ar from '../../../../diwan/messages/ar.json' with { type: 'json' };
import { codeIn, logSize } from './fidraq';

export type Lang = 'en' | 'ar';
type Key = keyof typeof en;

export function copy(lang: Lang) {
  const messages: Record<Key, string> = lang === 'ar' ? ar : en;
  return (key: Key, params: Record<string, string> = {}) => messages[key].replace(/\{(\w+)\}/g, (_, name: string) => (name in params ? `\u2068${params[name]}\u2069` : `{${name}}`));
}

export const dashboard = () => {
  const url = process.env.KHAZINA_TEST_DASHBOARD_URL;
  if (!url) throw new Error('KHAZINA_TEST_DASHBOARD_URL is not set: global setup sets it before any test runs');
  return url;
};

let people = 0;
export function newEmail(name: string): string {
  people += 1;
  return `${name}.${Date.now().toString(36)}${people}@example.com`;
}

export async function emailCode(email: string, since: number): Promise<string> {
  let code: string | undefined;
  await expect.poll(() => (code = codeIn(email, since)), { message: `a sign-in code for ${email} in the backend log`, timeout: 10000 }).toBeTruthy();
  return code!;
}

export async function askForCode(page: Page, lang: Lang, email: string): Promise<number> {
  const t = copy(lang);
  await page.goto(`${dashboard()}/sign-in`);
  await expect(page.getByRole('heading', { name: t('sign_in_title') })).toBeVisible();
  const since = logSize();
  await page.getByLabel(t('sign_in_email_label')).fill(email);
  await page.getByRole('button', { name: t('sign_in_continue') }).click();
  await expect(page.getByRole('heading', { name: t('sign_in_code_title') })).toBeVisible();
  return since;
}

export async function enterCode(page: Page, lang: Lang, code: string) {
  await page.getByLabel(copy(lang)('sign_in_code_label')).fill(code);
}

export async function signInThroughDashboard(page: Page, lang: Lang, email: string) {
  const since = await askForCode(page, lang, email);
  await enterCode(page, lang, await emailCode(email, since));
}

export async function onboard(page: Page, lang: Lang, name: string, business: string) {
  const t = copy(lang);
  await expect(page.getByRole('heading', { name: t('welcome_title') })).toBeVisible();
  await page.getByLabel(t('welcome_name_label')).fill(name);
  await page.getByLabel(t('welcome_business_label')).fill(business);
  await page.getByRole('button', { name: t('welcome_create') }).click();
}

export async function expectHome(page: Page, lang: Lang) {
  await expect(page.getByRole('heading', { name: copy(lang)('home_title'), level: 1 })).toBeVisible();
  await expect(page.locator('html')).toHaveAttribute('dir', lang === 'ar' ? 'rtl' : 'ltr');
}
