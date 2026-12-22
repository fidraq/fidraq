import type { DescService } from '@bufbuild/protobuf';
import { ConnectError, createClient, type Client, type Interceptor } from '@connectrpc/connect';
import { createConnectTransport } from '@connectrpc/connect-web';
import { AuthService } from '@fidraq/proto/fidraq/dashboard/auth/v1/auth_pb';
import { ErrorInfoSchema } from '@fidraq/proto/google/rpc/error_details_pb';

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
