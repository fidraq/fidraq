import { timingSafeEqual } from 'crypto';
import fs from 'fs';
import http from 'http';
import path from 'path';
import { pipeline } from 'stream';

export const payerIP = '8.8.8.8';

const keyHeader = 'x-fidraq-e2e-key';
export const edgeAnswerHeader = 'x-fidraq-e2e-edge';

export function tunnelHeaders(): Record<string, string> {
  const key = process.env.KHAZINA_TEST_EDGE_KEY;
  if (!key) throw new Error('the edge key is missing; global setup sets it before any test runs');
  return { [keyHeader]: key };
}

const gatewayNotification = /^\/v1\/gateways\/gw_[A-Za-z0-9]+\/notifications$/;

function fromTheGateway(req: http.IncomingMessage): boolean {
  return req.method === 'POST' && gatewayNotification.test(req.url ?? '');
}

function holdsKey(sent: string | string[] | undefined, key: Buffer): boolean {
  if (typeof sent !== 'string') return false;
  const given = Buffer.from(sent);
  return given.length === key.length && timingSafeEqual(given, key);
}

export type Upstreams = { api: number; dashboard: number };

export async function startEdge(key: string): Promise<{ server: http.Server; port: number; pointAt: (ports: Upstreams) => void }> {
  const expected = Buffer.from(key);
  let upstreams: Upstreams | undefined;
  let dashboardHost = '';
  const log = path.resolve(__dirname, '..', 'logs', 'edge.log');
  fs.mkdirSync(path.dirname(log), { recursive: true });
  fs.writeFileSync(log, '');
  const note = (line: string) => fs.appendFileSync(log, `${new Date().toISOString()} ${line}\n`);

  const edge = http.createServer((req, res) => {
    const started = Date.now();
    const label = `${req.method} ${req.url?.split('?')[0]}`;
    if (!holdsKey(req.headers[keyHeader], expected) && !fromTheGateway(req)) {
      note(`deny ${label}`);
      req.resume();
      res.writeHead(404, { [edgeAnswerHeader]: 'no key' }).end();
      return;
    }
    if (!upstreams) {
      note(`wait ${label}`);
      req.resume();
      res.writeHead(503, { [edgeAnswerHeader]: 'khazina is not up yet' }).end();
      return;
    }
    const { [keyHeader]: _, ...headers } = req.headers;
    note(`in   ${label} ${req.headers['content-type'] ?? ''} ${req.headers['content-length'] ?? 'chunked?'}`);
    const upstream = http.request(
      {
        host: '127.0.0.1',
        port: req.headers.host === dashboardHost ? upstreams.dashboard : upstreams.api,
        method: req.method,
        path: req.url,
        headers: { ...headers, 'x-forwarded-for': payerIP },
      },
      (answer) => {
        note(`out  ${label} ${answer.statusCode} ${Date.now() - started}ms`);
        if (res.destroyed) {
          note(`gone ${label} the client left before the answer`);
          answer.resume();
          return;
        }
        res.writeHead(answer.statusCode ?? 502, answer.headers);
        pipeline(answer, res, (err) => err && note(`fail ${label} answer: ${err.message}`));
      },
    );
    res.on('close', () => {
      if (!res.writableFinished) upstream.destroy();
    });
    upstream.on('error', (err) => {
      if (res.destroyed) {
        note(`gone ${label} the client left before the answer`);
        return;
      }
      note(`fail ${label} upstream: ${err.message} after ${Date.now() - started}ms`);
      if (!res.headersSent) res.writeHead(502, { [edgeAnswerHeader]: `no answer from behind the edge, ${(err as NodeJS.ErrnoException).code ?? 'no error code'}` });
      res.end();
    });
    pipeline(req, upstream, (err) => err && note(`fail ${label} request: ${err.message}`));
  });
  await new Promise<void>((resolve) => edge.listen(0, '127.0.0.1', resolve));
  const address = edge.address();
  if (address === null || typeof address === 'string') throw new Error('the edge proxy has no port');
  dashboardHost = `localhost:${address.port}`;
  return {
    server: edge,
    port: address.port,
    pointAt: (ports: Upstreams) => {
      upstreams = ports;
    },
  };
}
