import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { parse } from 'yaml';

type Schema = {
  $ref?: string;
  type?: string | string[];
  title?: string;
  description?: string;
  readOnly?: boolean;
  writeOnly?: boolean;
  enum?: string[];
  examples?: unknown[];
  properties?: Record<string, Schema>;
  additionalProperties?: Schema;
  items?: Schema;
  oneOf?: Schema[];
  anyOf?: Schema[];
  allOf?: Schema[];
  not?: { required?: string[] };
  pattern?: string;
  format?: string;
  minLength?: number;
  maxLength?: number;
};

type Parameter = { name: string; in: 'path' | 'query' | 'header'; description?: string; required?: boolean; schema: Schema };

type RawOperation = {
  tags: string[];
  summary: string;
  description?: string;
  operationId: string;
  parameters?: Parameter[];
  requestBody?: { description?: string; content: { 'application/json': { schema: Schema } } };
  responses: Record<string, { content?: { 'application/json': { schema: Schema } } }>;
};

type Document = {
  info: { title: string; version: string; description: string };
  servers: { url: string }[];
  paths: Record<string, Record<string, RawOperation>>;
  components: { schemas: Record<string, Schema> };
  tags: { name: string; description?: string }[];
};

export type Field = {
  name: string;
  type: string;
  required: boolean;
  immutable: boolean;
  description: string;
  values: string[];
  children: Field[];
};

export type Samples = { curl: string; node: string; python: string; go: string };

export type Operation = {
  slug: string;
  title: string;
  description: string;
  method: string;
  path: string;
  pathParams: Field[];
  queryParams: Field[];
  headers: Field[];
  body: Field[];
  returns: string;
  samples: Samples;
  minimal: Samples;
  response: string;
};

export type Resource = {
  slug: string;
  title: string;
  description: string;
  operations: Operation[];
};

export const referenceDescription = 'A REST API with JSON bodies. Every call takes your secret key and answers in JSON; field names are lowerCamelCase.';

export const apiBase = 'https://api.fidraq.com';
export const sampleTime = '2026-12-21T09:30:00Z';
const laterTime = '2026-12-22T09:30:00Z';
const settledTime = '2026-12-21T09:42:00Z';

const order = [
  'CheckoutSessionService',
  'PaymentIntentService',
  'PaymentLinkService',
  'EventService',
  'PaymentMethodDomainService',
  'PaymentSettingsService',
];

const methodOrder = ['post', 'get', 'patch', 'delete'];

const doc = parse(readFileSync(resolve(process.cwd(), '../openapi/payments-v1.yaml'), 'utf8')) as Document;
const schemas = doc.components.schemas;

const camelOf = new Map<string, string>();
for (const schema of Object.values(schemas)) {
  for (const [name, prop] of Object.entries(schema.properties ?? {})) {
    if (prop.title && prop.title.includes('_') && prop.title !== name) camelOf.set(prop.title, name);
  }
}

const deref = (s: Schema): Schema => {
  if (!s.$ref) return s;
  const target = schemas[s.$ref.replace('#/components/schemas/', '')];
  if (!target) throw new Error(`the OpenAPI file points at ${s.$ref}, which it does not define`);
  return { ...target, ...s, $ref: undefined, description: s.description ?? target.description, type: target.type ?? s.type };
};

const refName = (s: Schema) => (s.$ref ?? '').replace('#/components/schemas/', '');

export function prose(text: string | undefined): string {
  const flat = (text ?? '').replace(/^\((OPTIONAL|REQUIRED|IMMUTABLE)\)\s*/, '').replace(/\s*\n\s*/g, ' ').trim();
  return flat.replace(/\b[a-z]+(?:_[a-z0-9]+)+\b/g, (word) => camelOf.get(word) ?? word);
}

const optional = (s: Schema) => /^\(OPTIONAL\)/.test(s.description ?? '');
const immutable = (s: Schema) => /^\(IMMUTABLE\)/.test(s.description ?? '');

const isTime = (s: Schema) => refName(s) === 'google.protobuf.Timestamp';
const isDuration = (s: Schema) => refName(s) === 'google.protobuf.Duration';
const isMask = (s: Schema) => refName(s) === 'google.protobuf.FieldMask';

function typeLabel(raw: Schema): string {
  if (isTime(raw)) return 'timestamp';
  if (isDuration(raw)) return 'duration';
  if (isMask(raw)) return 'string';
  const s = deref(raw);
  if (s.enum) return 'enum';
  const t = Array.isArray(s.type) ? s.type.find((x) => x !== 'null') : s.type;
  if (t === 'array') return `array of ${typeLabel(s.items ?? {})}`;
  if (t === 'object' && s.additionalProperties) return 'map';
  if (t === 'object' || s.properties) return 'object';
  return t ?? 'object';
}

const enumValues = (raw: Schema) => (deref(raw).enum ?? []).filter((v) => !v.endsWith('_UNSPECIFIED'));

function fieldsOf(raw: Schema, mode: 'request' | 'response', depth = 0): Field[] {
  const s = deref(raw);
  if (depth > 3 || isTime(raw) || isDuration(raw)) return [];
  return Object.entries(s.properties ?? {})
    .filter(([, p]) => (mode === 'request' ? !p.readOnly : !p.writeOnly))
    .map(([name, p]) => {
      const inner = deref(p);
      const nested = inner.type === 'array' ? inner.items ?? {} : p;
      const nestedSchema = deref(nested);
      const hasChildren = !!nestedSchema.properties && !isTime(nested) && !isDuration(nested) && !nestedSchema.additionalProperties;
      return {
        name,
        type: typeLabel(p),
        required: mode === 'request' && !optional(p),
        immutable: immutable(p),
        description: prose(p.description ?? inner.description),
        values: enumValues(nested),
        children: hasChildren ? fieldsOf(nested, mode, depth + 1) : [],
      };
    });
}

type Shape = { mode: 'request' | 'response'; update?: boolean; verb?: string; settled?: { state: boolean } };

function example(raw: Schema, shape: Shape, depth = 0, name = ''): unknown {
  if (depth > 6) return undefined;
  if (isTime(raw)) {
    if (name === 'expireTime') return laterTime;
    if (shape.verb && (name === `${shape.verb}Time` || name === 'updateTime')) return settledTime;
    return sampleTime;
  }
  if (isDuration(raw)) return '1800s';
  const s = deref(raw);
  if (shape.verb && name === 'state' && s.enum) {
    const ended = `STATE_${shape.verb.toUpperCase()}ED`;
    if (s.enum.includes(ended)) {
      if (shape.settled) shape.settled.state = true;
      return ended;
    }
  }
  if (s.examples && s.examples.length > 0) {
    const value = s.examples[0];
    if (value === '' || value === null) throw new Error(`the ${name || s.title} example in the OpenAPI file is empty; give it a real value or none`);
    return value;
  }
  if (s.enum) return shape.mode === 'request' ? enumValues(s)[0] : undefined;
  if (s.oneOf || s.anyOf) return example((s.oneOf ?? s.anyOf ?? [])[0], shape, depth + 1);
  const t = Array.isArray(s.type) ? s.type.find((x) => x !== 'null') : s.type;
  if (t === 'array') {
    const item = example(s.items ?? {}, shape, depth + 1);
    return item === undefined ? undefined : [item];
  }
  if (!s.properties) return undefined;
  const out: Record<string, unknown> = {};
  const endTime = shape.verb ? `${shape.verb}Time` : '';
  for (const [field, p] of Object.entries(s.properties)) {
    if (shape.mode === 'request' && p.readOnly) continue;
    if (shape.mode === 'response' && p.writeOnly) continue;
    const inner = deref(p);
    const isMessage = !!inner.properties && !isTime(p) && !isDuration(p);
    const fullyShown = isMessage && Object.values(inner.properties ?? {}).every((c) => !!deref(c).examples);
    let keep: boolean;
    if (isTime(p)) {
      keep = shape.mode === 'response' ? /^(create|update|expire)Time$/.test(field) || field === endTime : !optional(p);
    } else if (shape.mode === 'request') {
      keep = (!optional(p) || (!!inner.examples && !isMessage) || fullyShown) && !(shape.update && immutable(p));
    } else {
      keep = !!inner.examples || isMessage || inner.type === 'array' || (!!shape.verb && field === 'state');
    }
    if (!keep) continue;
    const value = example(p, shape, depth + 1, field);
    if (value === undefined) continue;
    if (typeof value === 'object' && value !== null && Object.keys(value).length === 0) continue;
    out[field] = value;
  }
  const exclusive = s.not?.required ?? [];
  for (const field of exclusive.filter((f) => f in out).slice(1)) delete out[field];
  return Object.keys(out).length > 0 ? out : undefined;
}

function requiredOnly(raw: Schema): Record<string, unknown> | undefined {
  const out: Record<string, unknown> = {};
  for (const [name, p] of Object.entries(deref(raw).properties ?? {})) {
    if (p.readOnly || optional(p)) continue;
    const value = example(p, { mode: 'request' }, 0, name);
    if (value !== undefined) out[name] = value;
  }
  return Object.keys(out).length > 0 ? out : undefined;
}

const sampleIds = new Map<string, string>();
const collectIds = (value: unknown) => {
  if (typeof value === 'string') {
    const m = value.match(/^([a-z]+_)[0-9A-Za-z]{22}$/);
    if (m && !sampleIds.has(m[1])) sampleIds.set(m[1], value);
  } else if (Array.isArray(value)) value.forEach(collectIds);
  else if (value && typeof value === 'object') Object.values(value).forEach(collectIds);
};
for (const schema of Object.values(schemas)) {
  for (const p of Object.values(schema.properties ?? {})) collectIds(p.examples?.[0]);
}

function idFor(param: Parameter): string {
  const prefix = param.schema.pattern?.match(/^\^([a-z]+_)/)?.[1];
  const id = prefix ? sampleIds.get(prefix) : undefined;
  if (!id) throw new Error(`no example id starting with ${prefix ?? '?'} for the ${param.name} parameter; add one to the protos`);
  return id;
}

const indent = (text: string, pad: string) => text.split('\n').join(`\n${pad}`);

const sampleKey = (seed: string) => {
  const hex = createHash('sha256').update(seed).digest('hex');
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-4${hex.slice(13, 16)}-${((parseInt(hex[16], 16) & 3) | 8).toString(16)}${hex.slice(17, 20)}-${hex.slice(20, 32)}`;
};

function samplesFor(method: string, path: string, query: Record<string, string>, body: unknown, idempotent: boolean): Samples {
  const key = sampleKey(`${method} ${path}`);
  const qs = new URLSearchParams(query).toString();
  const url = `${apiBase}${path}${qs ? `?${qs}` : ''}`;
  const json = body === undefined ? undefined : JSON.stringify(body, null, 2);
  const upper = method.toUpperCase();
  const curl = [
    `curl${upper === 'GET' ? '' : ` -X ${upper}`} ${qs ? `"${url}"` : url} \\`,
    `  -u "$FIDRAQ_SECRET_KEY:"${json || idempotent ? ' \\' : ''}`,
    ...(idempotent ? [`  -H "Idempotency-Key: ${key}"${json ? ' \\' : ''}`] : []),
    ...(json ? ['  -H "Content-Type: application/json" \\', `  -d '${indent(json, '  ')}'`] : []),
  ].join('\n');
  const nodeHeaders = [
    '    Authorization: `Bearer ${process.env.FIDRAQ_SECRET_KEY}`,',
    ...(json ? ["    'Content-Type': 'application/json',"] : []),
    ...(idempotent ? [`    'Idempotency-Key': '${key}',`] : []),
  ];
  const node = [
    `const res = await fetch('${url}', {`,
    `  method: '${upper}',`,
    '  headers: {',
    ...nodeHeaders,
    '  },',
    ...(json ? [`  body: JSON.stringify(${indent(json, '  ')}),`] : []),
    '});',
    "if (!res.ok) throw new Error(`Fidraq answered ${res.status}: ${await res.text()}`);",
    'const data = await res.json();',
  ].join('\n');
  const pyHeaders = [
    ...(idempotent ? [`    headers={"Idempotency-Key": "${key}"},`] : []),
  ];
  const python = [
    'import os',
    'import requests',
    '',
    `res = requests.${method}(`,
    `    "${apiBase}${path}",`,
    '    auth=(os.environ["FIDRAQ_SECRET_KEY"], ""),',
    ...(qs ? [`    params=${JSON.stringify(query)},`] : []),
    ...pyHeaders,
    ...(json ? [`    json=${indent(json.replace(/\btrue\b/g, 'True').replace(/\bfalse\b/g, 'False'), '    ')},`] : []),
    ')',
    'res.raise_for_status()',
    'data = res.json()',
  ].join('\n');
  const goBody = json ? `strings.NewReader(\`${indent(json, '\t')}\`)` : 'nil';
  const go = [
    `req, err := http.NewRequestWithContext(ctx, http.Method${upper[0] + upper.slice(1).toLowerCase()}, "${url}", ${goBody})`,
    'if err != nil {',
    '\treturn err',
    '}',
    'req.SetBasicAuth(os.Getenv("FIDRAQ_SECRET_KEY"), "")',
    ...(json ? ['req.Header.Set("Content-Type", "application/json")'] : []),
    ...(idempotent ? [`req.Header.Set("Idempotency-Key", "${key}")`] : []),
    'res, err := http.DefaultClient.Do(req)',
  ].join('\n');
  return { curl, node, python, go };
}

const words = (name: string) => name.replace(/Service$/, '').replace(/([a-z])([A-Z])/g, '$1 $2').toLowerCase();
const titleOf = (tag: string) => {
  const w = words(tag);
  const plural = w.endsWith('s') ? w : `${w}s`;
  return plural[0].toUpperCase() + plural.slice(1);
};
const slugOf = (text: string) => text.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '');

function build(): Resource[] {
  const byTag = new Map<string, Operation[]>();
  for (const [path, methods] of Object.entries(doc.paths)) {
    for (const [method, op] of Object.entries(methods)) {
      const params = op.parameters ?? [];
      const bodySchema = op.requestBody?.content['application/json'].schema;
      const okSchema = op.responses['200']?.content?.['application/json'].schema;
      if (!okSchema) throw new Error(`${op.operationId} has no 200 answer in the OpenAPI file`);
      let body = bodySchema ? example(bodySchema, { mode: 'request', update: method === 'patch' }) : undefined;
      if (bodySchema && body === undefined && method !== 'get') body = {};
      const query: Record<string, string> = {};
      for (const p of params.filter((x) => x.in === 'query')) {
        if (p.name === 'updateMask' && body && typeof body === 'object') query.updateMask = Object.keys(body).join(',');
        else if (p.required) query[p.name] = String(example(p.schema, { mode: 'request' }, 0, p.name) ?? '');
      }
      let filled = path;
      for (const p of params.filter((x) => x.in === 'path')) filled = filled.replace(`{${p.name}}`, idFor(p));
      const idempotent = params.some((p) => p.in === 'header' && p.name === 'Idempotency-Key');
      const verb = path.match(/:([a-z]+)$/)?.[1];
      const settled = { state: false };
      const answer = example(okSchema, { mode: 'response', verb, settled }) ?? {};
      if (verb && !settled.state) throw new Error(`${op.operationId} is a :${verb} method, but no state in its answer is STATE_${verb.toUpperCase()}ED; say in the protos what it leaves behind`);
      const toField = (p: Parameter): Field => ({
        name: p.name,
        type: typeLabel(p.schema),
        required: p.in === 'path' || !!p.required,
        immutable: false,
        description: prose(p.description),
        values: enumValues(p.schema.items ?? p.schema),
        children: [],
      });
      const operation: Operation = {
        slug: slugOf(op.summary),
        title: op.summary,
        description: prose(op.description),
        method: method.toUpperCase(),
        path,
        pathParams: params.filter((p) => p.in === 'path').map(toField),
        queryParams: params.filter((p) => p.in === 'query').map(toField),
        headers: params.filter((p) => p.in === 'header').map(toField),
        body: bodySchema ? fieldsOf(bodySchema, 'request') : [],
        returns: words(refName(okSchema).split('.').pop() ?? ''),
        samples: samplesFor(method, filled, query, body, idempotent),
        minimal: samplesFor(method, filled, query, bodySchema ? requiredOnly(bodySchema) : undefined, idempotent),
        response: JSON.stringify(answer, null, 2),
      };
      const tag = op.tags[0];
      byTag.set(tag, [...(byTag.get(tag) ?? []), operation]);
    }
  }
  const unknown = [...byTag.keys()].filter((t) => !order.includes(t));
  if (unknown.length > 0) throw new Error(`put these services in the reference order in src/lib/openapi.ts: ${unknown.join(', ')}`);
  return order
    .filter((tag) => byTag.has(tag))
    .map((tag) => ({
      slug: slugOf(titleOf(tag)),
      title: titleOf(tag),
      description: prose(doc.tags.find((t) => t.name === tag)?.description),
      operations: (byTag.get(tag) ?? []).sort(
        (a, b) => methodOrder.indexOf(a.method.toLowerCase()) - methodOrder.indexOf(b.method.toLowerCase()) || a.path.length - b.path.length,
      ),
    }));
}

export const resources = build();
export const apiInfo = { description: prose(doc.info.description), version: doc.info.version };

export function operationById(slug: string): Operation {
  for (const r of resources) {
    const found = r.operations.find((o) => o.slug === slug);
    if (found) return found;
  }
  throw new Error(`no operation ${slug} in the reference`);
}
