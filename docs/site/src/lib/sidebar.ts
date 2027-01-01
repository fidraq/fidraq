import { t, type Key } from './i18n';
import { resources } from './openapi';

export const guides: { key: Key; slugs: string[] }[] = [
  { key: 'sidebar.start', slugs: ['quickstart', 'ai-agents', 'api-keys', 'how-fidraq-works'] },
  { key: 'sidebar.accept', slugs: ['checkout-modes', 'idempotency'] },
  { key: 'sidebar.after', slugs: ['webhooks', 'errors', 'going-live'] },
  { key: 'sidebar.selfhost', slugs: ['self-host/kubernetes', 'self-host/backups', 'self-host/monitoring', 'self-host/operations', 'self-host/what-the-chart-runs'] },
];

export const referenceKey: Key = 'header.reference';

function referenceSidebar() {
  return {
    label: t(referenceKey),
    items: [
      { label: t('sidebar.overview'), link: '/api/' },
      ...resources.map((r) => ({
        label: r.title,
        collapsed: true,
        items: [
          { label: t('sidebar.allCalls'), link: `/api/${r.slug}/` },
          ...r.operations.map((o) => ({
            label: o.title,
            link: `/api/${r.slug}/#${o.slug}`,
            attrs: { 'data-method': o.method },
          })),
        ],
      })),
    ],
  };
}

export function sidebar() {
  return [...guides.map((g) => ({ label: t(g.key), items: g.slugs })), referenceSidebar()];
}
