import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { parse } from 'yaml';

type Schema = { $ref?: string; examples?: unknown[]; required?: string[]; properties?: Record<string, Schema> };

type Document = {
  servers: { url: string }[];
  paths: Record<string, Record<string, { operationId: string; requestBody?: { content: { 'application/json': { schema: Schema } } }; responses: Record<string, { content?: { 'application/json': { schema: Schema } } }> }>>;
  components: { schemas: Record<string, Schema> };
};

const doc: Document = parse(readFileSync(resolve(process.cwd(), '../docs/openapi/payments-v1.yaml'), 'utf8'));

function schemaOf(schema: Schema): Schema {
  if (!schema.$ref) return schema;
  const name = schema.$ref.replace('#/components/schemas/', '');
  const target = doc.components.schemas[name];
  if (!target) throw new Error(`The OpenAPI file points at ${name}, which it does not define`);
  return { ...target, ...schema, $ref: undefined };
}

function pick(schema: Schema, fields: (string | [string, string[]])[]): Record<string, unknown> {
  const whole = schemaOf(schema);
  const out: Record<string, unknown> = {};
  for (const field of fields) {
    const [name, inner] = typeof field === 'string' ? [field, undefined] : field;
    const property = whole.properties?.[name];
    if (!property) throw new Error(`The website shows the field ${name}, which the OpenAPI file no longer has`);
    if (inner) {
      out[name] = pick(property, inner);
      continue;
    }
    const value = schemaOf(property).examples?.[0];
    if (value === undefined || value === '') throw new Error(`The website shows the field ${name}, which has no example in the OpenAPI file`);
    out[name] = value;
  }
  return out;
}

function createCheckoutSession() {
  const path = '/v1/checkoutSessions';
  const operation = doc.paths[path]?.post;
  if (operation?.operationId !== 'CheckoutSessionService_CreateCheckoutSession') throw new Error(`POST ${path} is no longer the call that creates a checkout session`);
  const body = schemaOf(operation.requestBody!.content['application/json'].schema);
  const answer = operation.responses['200'].content!['application/json'].schema;
  const sent = JSON.stringify(pick(body, body.required ?? []), null, 2).replace(/\n/g, '\n  ');
  const request = [`curl -X POST ${doc.servers[0].url}${path} \\`, '  -u "$FIDRAQ_SECRET_KEY:" \\', '  -H "Idempotency-Key: $(uuidgen)" \\', '  -H "Content-Type: application/json" \\', `  -d '${sent}'`].join('\n');
  const response = JSON.stringify(pick(answer, ['id', 'url', 'state', ['paymentIntent', ['id', 'amount', 'currencyCode', 'state']]]), null, 2);
  return { request, response };
}

export const sample = createCheckoutSession();
