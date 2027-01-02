import type { Icon } from '@phosphor-icons/react/lib';
import { CheckIcon, ExclamationMarkIcon, HourglassMediumIcon, LinkBreakIcon, ProhibitIcon, XIcon } from '@phosphor-icons/react/ssr';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';

export const iconViewBox = 256;

const sources = {
  check: CheckIcon,
  exclamation: ExclamationMarkIcon,
  hourglass: HourglassMediumIcon,
  x: XIcon,
  prohibit: ProhibitIcon,
  'link-break': LinkBreakIcon,
} satisfies Record<string, Icon>;

export type IconName = keyof typeof sources;

function pathOf(name: string, icon: Icon): string {
  const svg = renderToStaticMarkup(createElement(icon, { weight: 'bold' }));
  if (!svg.includes(`viewBox="0 0 ${iconViewBox} ${iconViewBox}"`)) throw new Error(`the ${name} icon is no longer drawn on a ${iconViewBox} by ${iconViewBox} grid`);
  const paths = [...svg.matchAll(/<path d="([^"]+)"/g)].map((m) => m[1] ?? '');
  if (paths.length === 0 || svg.includes('<circle') || svg.includes('<rect') || svg.includes('opacity')) throw new Error(`the ${name} icon is no longer only filled paths, which the Go renderer needs`);
  return paths.join('');
}

export const icons = Object.fromEntries(Object.entries(sources).map(([name, icon]) => [name, pathOf(name, icon)])) as Record<IconName, string>;
