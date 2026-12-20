import './fixtures/types';
import { randomBytes } from 'crypto';
import fs from 'fs';
import path from 'path';
import { PostgreSqlContainer } from '@testcontainers/postgresql';
import { GenericContainer, Network, Wait } from 'testcontainers';
import { DB_CONFIG, generateTestEncryptionKey } from './fixtures/config';
import { connectSandboxGateway } from './fixtures/sandbox';
import { startEdge } from './fixtures/edge';
import { startTunnel } from './fixtures/tunnel';


async function globalSetup() {
  console.log('🔑 Generating test secrets...');
  const encryptionKey = generateTestEncryptionKey();

  console.log('🛜 Starting shared network...');
  const sharedNetwork = await new Network().start();

  console.log('🐘 Starting postgres...');
  const pgContainer = await new PostgreSqlContainer('postgres:18')
    .withNetwork(sharedNetwork)
    .withNetworkAliases('db')
    .withDatabase(DB_CONFIG.database)
    .withUsername(DB_CONFIG.user)
    .withPassword(DB_CONFIG.password)
    .start();

  const databaseUrl = pgContainer.getConnectionUri();

  console.log('🏗️  Building khazina...');
  const payImage = await GenericContainer
    .fromDockerfile(path.resolve(__dirname, '../..'), 'Dockerfile')
    .build();

  const containerDatabaseUrl = `postgres://${DB_CONFIG.user}:${DB_CONFIG.password}@db:${DB_CONFIG.port}/${DB_CONFIG.database}?sslmode=disable`;

  console.log('🗄️  Running migrations...');
  await payImage
    .withNetwork(sharedNetwork)
    .withEnvironment({ DATABASE_URL: containerDatabaseUrl })
    .withCommand(['/main', 'migrate'])
    .withWaitStrategy(Wait.forOneShotStartup())
    .start();

  console.log('💰 Starting khazina...');
  const payPort = 8080;

  console.log('🚇 Starting ephemeral tunnel...');
  const edgeKey = randomBytes(32).toString('base64url');
  process.env.KHAZINA_TEST_EDGE_KEY = edgeKey;
  const edge = await startEdge(edgeKey);
  globalThis.edge = edge.server;
  const edgeAddress = edge.server.address();
  if (edgeAddress === null || typeof edgeAddress === 'string') throw new Error('the edge proxy has no port');
  const [checkoutTunnel, apiTunnel] = await Promise.all([startTunnel(edgeAddress.port, 'checkout'), startTunnel(edgeAddress.port, 'api')]);
  globalThis.tunnels = [checkoutTunnel.process, apiTunnel.process];
  const baseUrl = checkoutTunnel.publicUrl;
  const apiUrl = apiTunnel.publicUrl;
  const logFile = path.resolve(__dirname, 'logs', 'khazina.log');
  fs.mkdirSync(path.dirname(logFile), { recursive: true });
  fs.writeFileSync(logFile, '');
  const payContainer = await payImage
    .withLogConsumer((stream) => {
      stream.on('data', (line) => {
        fs.appendFileSync(logFile, line);
        console.log(`[BACKEND]: ${line}`);
      });
    })
    .withNetwork(sharedNetwork)
    .withCommand(['/main'])
    .withEnvironment({
      DATABASE_URL: containerDatabaseUrl,
      PORT: payPort.toString(),
      ENCRYPTION_KEY: encryptionKey,
      EMAILER: 'stdout',
      DASHBOARD_URL: `http://localhost:${edgeAddress.port}`,
      CHECKOUT_URL: baseUrl,
      API_URL: apiUrl,
      TRUSTED_PROXIES: '10.0.0.0/8,172.16.0.0/12,192.168.0.0/16',
      CHECKOUT_CALLS_PER_MINUTE: '600',
      SIGN_IN_EMAILS_PER_MINUTE: '600',
    })
    .withExposedPorts(payPort)
    .withWaitStrategy(Wait.forHttp('/health', payPort))
    .start();

  edge.pointAt(payContainer.getMappedPort(payPort));
  console.log(`✅ App is live at: ${baseUrl}`);

  process.env.KHAZINA_TEST_ENCRYPTION_KEY = encryptionKey;
  process.env.KHAZINA_TEST_DATABASE_URL = databaseUrl;
  process.env.KHAZINA_TEST_BASE_URL = baseUrl;
  process.env.KHAZINA_TEST_API_URL = apiUrl;
  process.env.KHAZINA_TEST_DASHBOARD_URL = `http://localhost:${edgeAddress.port}`;
  process.env.KHAZINA_TEST_LOG = logFile;

  console.log('💳 Connecting the sandbox merchant to the MPGS sandbox...');
  await connectSandboxGateway();

  globalThis.pgContainer = pgContainer;
  globalThis.payContainer = payContainer;
  globalThis.sharedNetwork = sharedNetwork;
}

export default globalSetup;
