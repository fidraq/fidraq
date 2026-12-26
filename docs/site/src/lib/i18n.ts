import en from '../i18n/en.json';

export type Key = keyof typeof en;

export function t(key: Key, values: Record<string, string> = {}): string {
  return en[key].replace(/\{(\w+)\}/g, (whole, name: string) => {
    if (!(name in values)) throw new Error(`${key} needs a value for {${name}}`);
    return values[name];
  });
}
