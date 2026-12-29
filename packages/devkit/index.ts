import { create, fromJson, getOption, toJson, type DescMessage, type DescService, type JsonObject, type JsonValue } from '@bufbuild/protobuf';
import { Code, ConnectError, createClient, type Client, type Interceptor, type Transport } from '@connectrpc/connect';
import { createConnectTransport } from '@connectrpc/connect-web';
import { AuthService } from '@fidraq/proto/fidraq/dashboard/auth/v1/auth_pb';
import { http } from '@fidraq/proto/google/api/annotations_pb';
import { BadRequestSchema, ErrorInfoSchema, LocalizedMessageSchema } from '@fidraq/proto/google/rpc/error_details_pb';

export const sessionCookie = '__Host-fidraq_session';
export const signInCookie = '__Host-fidraq_sign_in';

export type Credentials = {
  bearer?: string;
  session?: string;
  headers?: () => Record<string, string>;
};

export function client<S extends DescService>(service: S, baseUrl: string, credentials: Credentials = {}): Client<S> {
  const sign: Interceptor = (next) => (req) => {
    for (const [name, value] of Object.entries(credentials.headers?.() ?? {})) req.header.set(name, value);
    if (credentials.session) req.header.set('Cookie', `${sessionCookie}=${credentials.session}`);
    if (credentials.bearer) req.header.set('Authorization', `Bearer ${credentials.bearer}`);
    return next(req);
  };
  return createClient(service, createConnectTransport({ baseUrl, interceptors: [sign] }));
}

const detailTypes: DescMessage[] = [ErrorInfoSchema, LocalizedMessageSchema, BadRequestSchema];
const codes: Record<string, Code> = {
  CANCELLED: Code.Canceled,
  UNKNOWN: Code.Unknown,
  INVALID_ARGUMENT: Code.InvalidArgument,
  DEADLINE_EXCEEDED: Code.DeadlineExceeded,
  NOT_FOUND: Code.NotFound,
  ALREADY_EXISTS: Code.AlreadyExists,
  PERMISSION_DENIED: Code.PermissionDenied,
  RESOURCE_EXHAUSTED: Code.ResourceExhausted,
  FAILED_PRECONDITION: Code.FailedPrecondition,
  ABORTED: Code.Aborted,
  OUT_OF_RANGE: Code.OutOfRange,
  UNIMPLEMENTED: Code.Unimplemented,
  INTERNAL: Code.Internal,
  UNAVAILABLE: Code.Unavailable,
  DATA_LOSS: Code.DataLoss,
  UNAUTHENTICATED: Code.Unauthenticated,
};

function query(into: URLSearchParams, name: string, value: JsonValue) {
  if (Array.isArray(value)) for (const item of value) query(into, name, item);
  else if (value !== null && typeof value === 'object') for (const [key, inner] of Object.entries(value)) query(into, `${name}.${key}`, inner);
  else if (value !== null) into.append(name, String(value));
}

function refusal(status: number, body: string): ConnectError {
  let failure: { status?: string; message?: string; details?: JsonObject[] } | undefined;
  try {
    failure = JSON.parse(body).error;
  } catch {
    failure = undefined;
  }
  if (!failure) return new ConnectError(`the API answered ${status} without an error body: ${body.slice(0, 200)}`, Code.Unknown);
  const details = (failure.details ?? []).flatMap(({ '@type': type, ...fields }) => {
    const desc = detailTypes.find((d) => `type.googleapis.com/${d.typeName}` === type);
    return desc ? [{ desc, value: fromJson(desc, fields) }] : [];
  });
  return new ConnectError(failure.message ?? '', codes[failure.status ?? ''] ?? Code.Unknown, undefined, details);
}

export function restClient<S extends DescService>(service: S, baseUrl: string, credentials: Credentials = {}): Client<S> {
  const transport: Transport = {
    async unary(method, signal, _timeoutMs, header, input) {
      const rule = getOption(method, http);
      if (rule.pattern.case === undefined || rule.pattern.case === 'custom') throw new Error(`${method.parent.typeName}.${method.name} has no REST route`);
      const fields = toJson(method.input, create(method.input, input)) as JsonObject;
      const take = (protoName: string) => {
        const key = method.input.fields.find((f) => f.name === protoName)?.jsonName ?? protoName;
        const value = fields[key];
        delete fields[key];
        return value;
      };
      const url = new URL(baseUrl + rule.pattern.value.replace(/\{(\w+)\}/g, (_, name: string) => encodeURIComponent(String(take(name) ?? ''))));
      const body = rule.body === '*' ? fields : rule.body ? (take(rule.body) ?? {}) : undefined;
      if (rule.body !== '*') for (const [name, value] of Object.entries(fields)) query(url.searchParams, name, value);
      const headers = new Headers(header);
      for (const [name, value] of Object.entries(credentials.headers?.() ?? {})) headers.set(name, value);
      if (credentials.bearer) headers.set('Authorization', `Bearer ${credentials.bearer}`);
      if (body !== undefined) headers.set('Content-Type', 'application/json');
      const res = await fetch(url, { method: rule.pattern.case.toUpperCase(), headers, signal, body: body === undefined ? undefined : JSON.stringify(body) });
      const text = await res.text();
      if (!res.ok) throw refusal(res.status, text);
      return { stream: false, service: method.parent, method, header: res.headers, trailer: new Headers(), message: fromJson(method.output, JSON.parse(text)) };
    },
    stream() {
      throw new Error('the REST API has no streams');
    },
  };
  return createClient(service, transport);
}

export function reason(err: unknown): string | undefined {
  if (!(err instanceof ConnectError)) return undefined;
  return err.findDetails(ErrorInfoSchema)[0]?.reason;
}

function cookieFrom(headers: Headers | undefined, name: string): string {
  for (const line of headers?.getSetCookie() ?? []) {
    const [pair] = line.split(';');
    const at = pair.indexOf('=');
    if (pair.slice(0, at) === name && at + 1 < pair.length) return pair.slice(at + 1);
  }
  throw new Error(`the sign-in answer set no ${name} cookie`);
}

export type SignIn = {
  dashboardApi: string;
  email: string;
  code: () => Promise<string | undefined>;
  headers?: () => Record<string, string>;
};

export async function signIn({ dashboardApi, email, code, headers }: SignIn): Promise<string> {
  let started: Headers | undefined;
  await client(AuthService, dashboardApi, { headers }).startEmailSignIn({ email }, { onHeader: (h) => (started = h) });
  const browser = cookieFrom(started, signInCookie);
  const verify = client(AuthService, dashboardApi, { headers: () => ({ ...headers?.(), Cookie: `${signInCookie}=${browser}` }) });
  for (let i = 0; i < 50; i++) {
    const found = await code();
    if (found) {
      let verified: Headers | undefined;
      await verify.verifyEmailCode({ code: found }, { onHeader: (h) => (verified = h) });
      return cookieFrom(verified, sessionCookie);
    }
    await new Promise((resolve) => setTimeout(resolve, 200));
  }
  throw new Error(`no sign-in code for ${email} arrived within 10 seconds`);
}
