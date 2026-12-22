import { sidebarLabel } from './i18n';
import { resources } from './openapi';

export function referenceSidebar() {
  return {
    ...sidebarLabel('header.reference'),
    items: [
      { ...sidebarLabel('sidebar.overview'), link: '/api/' },
      ...resources.map((r) => ({
        label: r.title,
        collapsed: true,
        items: [
          { ...sidebarLabel('sidebar.allCalls'), link: `/api/${r.slug}/` },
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
