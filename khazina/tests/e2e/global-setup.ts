import './fixtures/types';
import { execFileSync } from 'child_process';
import { randomBytes } from 'crypto';
import fs from 'fs';
import path from 'path';
import { PostgreSqlContainer } from '@testcontainers/postgresql';
import { GenericContainer, Network, Wait } from 'testcontainers';
import { DB_CONFIG, generateTestEncryptionKey } from './fixtures/config';
import { connectSandboxGateway } from './fixtures/sandbox';
import { startEdge } from './fixtures/edge';
import { fixedTunnelSettings, startFixedTunnel, startTunnel, warnAboutQuickTunnels } from './fixtures/tunnel';
import { mailCertificates } from './fixtures/mail';


async function globalSetup() {
  console.log('🔑 Generating test secrets...');
  const encryptionKey = generateTestEncryptionKey();

  console.log('🛜 Starting shared network...');
  const sharedNetwork = await new Network().start();

  console.log('🐘 Starting postgres...');
  const pgContainer = await new PostgreSqlContainer('postgres:19.0')
    .withNetwork(sharedNetwork)
    .withNetworkAliases('db')
    .withDatabase(DB_CONFIG.database)
    .withUsername(DB_CONFIG.user)
    .withPassword(DB_CONFIG.password)
    .start();

  const databaseUrl = pgContainer.getConnectionUri();

  const repoRoot = path.resolve(__dirname, '../../..');
  const payImage = process.env.KHAZINA_E2E_IMAGE || 'fidraq-e2e-khazina';
  if (!process.env.KHAZINA_E2E_IMAGE) {
    console.log('🏗️  Building khazina...');
    execFileSync('docker', ['build', '--quiet', '--file', path.join(repoRoot, 'khazina/Dockerfile'), '--tag', payImage, path.join(repoRoot, 'khazina')], { stdio: ['ignore', 'ignore', 'inherit'] });
  }

  const containerDatabaseUrl = `postgres://${DB_CONFIG.user}:${DB_CONFIG.password}@db:${DB_CONFIG.port}/${DB_CONFIG.database}?sslmode=disable`;

  const dashboardImage = process.env.KHAZINA_E2E_DASHBOARD_IMAGE || 'fidraq-e2e-diwan';
  if (!process.env.KHAZINA_E2E_DASHBOARD_IMAGE) {
    console.log('🖥️  Building the dashboard image...');
    execFileSync('docker', ['build', '--quiet', '--file', path.join(repoRoot, 'diwan/Dockerfile'), '--target', 'prod', '--tag', dashboardImage, repoRoot], { stdio: ['ignore', 'ignore', 'inherit'] });
  }

  console.log('📬 Starting Mailpit, which only takes mail over STARTTLS...');
  const certificates = mailCertificates('mail');
  const mailContainer = await new GenericContainer('axllent/mailpit:v1.34.0')
    .withNetwork(sharedNetwork)
    .withNetworkAliases('mail')
    .withCopyFilesToContainer([
      { source: certificates.cert, target: '/certs/mail.pem', mode: 0o644 },
      { source: certificates.key, target: '/certs/mail.key', mode: 0o644 },
    ])
    .withCommand(['--smtp-tls-cert', '/certs/mail.pem', '--smtp-tls-key', '/certs/mail.key', '--smtp-require-starttls'])
    .withExposedPorts(8025)
    .withWaitStrategy(Wait.forHttp('/livez', 8025))
    .start();
  globalThis.mailContainer = mailContainer;
  fs.rmSync(certificates.key);
  process.env.KHAZINA_TEST_MAILPIT_URL = `http://${mailContainer.getHost()}:${mailContainer.getMappedPort(8025)}`;

  console.log('💰 Starting khazina...');
  const payPort = 8080;

  console.log('🚇 Starting the tunnel...');
  const edgeKey = randomBytes(32).toString('base64url');
  process.env.KHAZINA_TEST_EDGE_KEY = edgeKey;
  const fixed = fixedTunnelSettings();
  const edge = await startEdge(edgeKey);
  globalThis.edge = edge.server;
  const dashboardUrl = `http://localhost:${edge.port}`;
  let baseUrl: string;
  let apiUrl: string;
  if (fixed) {
    const tunnel = await startFixedTunnel(fixed, edge.port);
    globalThis.tunnels = [tunnel.process];
    baseUrl = tunnel.checkoutUrl;
    apiUrl = tunnel.apiUrl;
  } else {
    warnAboutQuickTunnels();
    const [checkoutTunnel, apiTunnel] = await Promise.all([startTunnel(edge.port, 'checkout'), startTunnel(edge.port, 'api')]);
    globalThis.tunnels = [checkoutTunnel.process, apiTunnel.process];
    baseUrl = checkoutTunnel.publicUrl;
    apiUrl = apiTunnel.publicUrl;
  }
  const logFile = path.resolve(__dirname, 'logs', 'khazina.log');
  fs.mkdirSync(path.dirname(logFile), { recursive: true });
  fs.writeFileSync(logFile, '');
  const payContainer = await new GenericContainer(payImage)
    .withLogConsumer((stream) => {
      stream.on('data', (line) => {
        fs.appendFileSync(logFile, line);
        console.log(`[BACKEND]: ${line}`);
      });
    })
    .withNetwork(sharedNetwork)
    .withNetworkAliases('khazina')
    .withCommand(['/main'])
    .withCopyFilesToContainer([{ source: certificates.ca, target: '/etc/fidraq-e2e/ca.pem', mode: 0o644 }])
    .withEnvironment({
      SSL_CERT_DIR: '/etc/fidraq-e2e:/etc/ssl/certs',
      DATABASE_URL: containerDatabaseUrl,
      PORT: payPort.toString(),
      ENCRYPTION_KEY: encryptionKey,
      MAIL_FROM: 'Fidraq <no-reply@fidraq.test>',
      SMTP_ADDR: 'mail:1025',
      DASHBOARD_URL: dashboardUrl,
      CHECKOUT_URL: baseUrl,
      API_URL: apiUrl,
      TRUSTED_PROXIES: '10.0.0.0/8,172.16.0.0/12,192.168.0.0/16',
      CHECKOUT_CALLS_PER_MINUTE: '600',
      LINK_OPENS_PER_MINUTE: '600',
      SIGN_IN_EMAILS_PER_MINUTE: '600',
      LEGAL_TERMS_URL_EN: 'https://shop.example/legal/terms/',
      LEGAL_TERMS_URL_AR: 'https://shop.example/ar/legal/terms/',
      LEGAL_PRIVACY_URL_EN: 'https://shop.example/legal/privacy/',
      LEGAL_PRIVACY_URL_AR: 'https://shop.example/ar/legal/privacy/',
    })
    .withExposedPorts(payPort)
    .withWaitStrategy(Wait.forHttp('/health', payPort))
    .start();

  fs.rmSync(certificates.dir, { recursive: true, force: true });

  console.log('🖥️  Starting the dashboard...');
  const dashboardContainer = await new GenericContainer(dashboardImage)
    .withNetwork(sharedNetwork)
    .withEnvironment({ KHAZINA_URL: `http://khazina:${payPort}`, CHECKOUT_URL: baseUrl, TERMS_URL_EN: 'https://shop.example/legal/terms/', TERMS_URL_AR: 'https://shop.example/ar/legal/terms/', PRIVACY_URL_EN: 'https://shop.example/legal/privacy/', PRIVACY_URL_AR: 'https://shop.example/ar/legal/privacy/' })
    .withExposedPorts(8080)
    .withWaitStrategy(Wait.forHttp('/', 8080))
    .start();
  globalThis.dashboardContainer = dashboardContainer;

  edge.pointAt({ api: payContainer.getMappedPort(payPort), dashboard: dashboardContainer.getMappedPort(8080) });
  console.log(`✅ App is live at: ${baseUrl}`);

  process.env.KHAZINA_TEST_ENCRYPTION_KEY = encryptionKey;
  process.env.KHAZINA_TEST_DATABASE_URL = databaseUrl;
  process.env.KHAZINA_TEST_BASE_URL = baseUrl;
  process.env.KHAZINA_TEST_API_URL = apiUrl;
  process.env.KHAZINA_TEST_DASHBOARD_URL = dashboardUrl;
  process.env.KHAZINA_TEST_LOG = logFile;

  console.log('💳 Connecting the sandbox merchant to the MPGS sandbox...');
  await connectSandboxGateway();

  globalThis.pgContainer = pgContainer;
  globalThis.payContainer = payContainer;
  globalThis.sharedNetwork = sharedNetwork;
}

export default globalSetup;
