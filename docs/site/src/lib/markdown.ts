import { agentPrompt } from './prompt';
import { operationById, resources, type Field, type Operation, type Resource } from './openapi';
import { translator, type Lang } from './i18n';
import { reasons } from './reasons';
import { cardTable, markdownTable, statusTable } from './tables';

const fence = (lang: string, body: string) => `\`\`\`${lang}\n${body}\n\`\`\``;

function fieldLines(fields: Field[], depth = 0): string[] {
  const pad = '  '.repeat(depth);
  return fields.flatMap((f) => [
    `${pad}- \`${f.name}\` (${f.type}${f.required ? ', required' : ''}${f.immutable ? ", can't be changed" : ''})${f.description ? `: ${f.description}` : ''}${f.values.length > 0 ? ` One of ${f.values.map((v) => `\`${v}\``).join(', ')}.` : ''}`,
    ...fieldLines(f.children, depth + 1),
  ]);
}

export function operationMarkdown(o: Operation): string {
  const parts = [`## ${o.title}`, `\`${o.method} ${o.path}\``, o.description];
  const section = (title: string, fields: Field[]) => (fields.length > 0 ? [`### ${title}`, fieldLines(fields).join('\n')] : []);
  parts.push(...section('Path parameters', o.pathParams), ...section('Query parameters', o.queryParams), ...section('Headers', o.headers), ...section('Body', o.body));
  parts.push('### Request', fence('sh', o.samples.curl), `### Response (a ${o.returns})`, fence('json', o.response));
  return parts.filter(Boolean).join('\n\n');
}

export function resourceMarkdown(r: Resource): string {
  return [`# ${r.title}`, r.description, 'Base address: `https://api.fidraq.com`. Authenticate with your secret key as a bearer token.', ...r.operations.map(operationMarkdown)].join('\n\n');
}

export function referenceIndexMarkdown(description: string): string {
  return [
    '# Fidraq API reference',
    description,
    ...resources.map((r) => `## ${r.title}\n\n${r.description}\n\n${r.operations.map((o) => `- [${o.title}](/api/${r.slug}.md): \`${o.method} ${o.path}\``).join('\n')}`),
  ].join('\n\n');
}

function reasonTable(lang: Lang): string {
  const t = translator(lang);
  const rows = reasons(lang).map((r) => `| \`${r.reason}\` | ${r.message.replace(/\|/g, '\\|')} |`);
  return [`| ${t('reasons.reason')} | ${t('reasons.message')} |`, '|---|---|', ...rows].join('\n');
}

export function pageMarkdown(lang: Lang, title: string, description: string | undefined, body: string): string {
  const cleaned = body
    .replace(/^import .*;\s*$/gm, '')
    .replace(/^\s*<\/?Steps>\s*$/gm, '')
    .replace(/<Reasons \/>/g, () => reasonTable(lang))
    .replace(/<HttpStatuses \/>/g, () => markdownTable(statusTable(lang)))
    .replace(/<TestCards \/>/g, () => markdownTable(cardTable(lang), [0, 1, 2]))
    .replace(/<AgentPrompt[^>]*\/>/g, () => fence('text', agentPrompt))
    .replace(/<Example op="([a-z-]+)"[^>]*\/>/g, (_, op: string) => fence('sh', operationById(op).samples.curl))
    .replace(/<Home[^>]*\/>/g, '')
    .replace(/\n{3,}/g, '\n\n')
    .trim();
  return [`# ${title}`, description ? `> ${description}` : '', cleaned].filter(Boolean).join('\n\n') + '\n';
}
