import './fixtures/types';
import { randomBytes } from 'crypto';
import fs from 'fs';
import net from 'net';
import path from 'path';
import { PostgreSqlContainer } from '@testcontainers/postgresql';
import { GenericContainer, Network, Wait } from 'testcontainers';
import { DB_CONFIG, generateTestEncryptionKey, generateTestJWTKey } from './fixtures/config';
import { connectSandboxGateway } from './fixtures/sandbox';
import { startEdge } from './fixtures/edge';
import { startTunnel } from './fixtures/tunnel';

function freePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const server = net.createServer();
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const address = server.address();
      if (address === null || typeof address === 'string') {
        server.close();
        reject(new Error('could not read the free port'));
        return;
      }
      server.close(() => resolve(address.port));
    });
  });
}

async function globalSetup() {
  console.log('🔑 Generating test secrets...');
  const encryptionKey = generateTestEncryptionKey();
  const jwtKey = generateTestJWTKey();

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
  const hostPort = await freePort();

  console.log('🚇 Starting ephemeral tunnel...');
  const edgeKey = randomBytes(32).toString('base64url');
  process.env.KHAZINA_TEST_EDGE_KEY = edgeKey;
  const edge = await startEdge(hostPort, edgeKey);
  globalThis.edge = edge;
  const edgeAddress = edge.address();
  if (edgeAddress === null || typeof edgeAddress === 'string') throw new Error('the edge proxy has no port');
  const { process: tunnelProcess, publicUrl: baseUrl } = await startTunnel(edgeAddress.port);
  globalThis.tunnelProcess = tunnelProcess;
  const logFile = path.resolve(__dirname, 'logs', 'khazina.log');
  fs.mkdirSync(path.dirname(logFile), { recursive: true });
  fs.writeFileSync(logFile, '');
  fs.rmSync(`${logFile}.sign-in.lock`, { force: true });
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
      JWT_PRIVATE_KEY: jwtKey,
      EMAILER: 'stdout',
      DASHBOARD_URL: 'http://localhost:5173',
      CHECKOUT_URL: baseUrl,
      TRUSTED_PROXIES: '10.0.0.0/8,172.16.0.0/12,192.168.0.0/16',
    })
    .withExposedPorts({ container: payPort, host: hostPort })
    .withWaitStrategy(Wait.forHttp('/health', payPort))
    .start();

  console.log(`✅ App is live at: ${baseUrl}`);

  process.env.KHAZINA_TEST_ENCRYPTION_KEY = encryptionKey;
  process.env.KHAZINA_TEST_DATABASE_URL = databaseUrl;
  process.env.KHAZINA_TEST_BASE_URL = baseUrl;
  process.env.KHAZINA_TEST_LOG = logFile;

  console.log('💳 Connecting the sandbox merchant to the MPGS sandbox...');
  await connectSandboxGateway();

  globalThis.pgContainer = pgContainer;
  globalThis.payContainer = payContainer;
  globalThis.sharedNetwork = sharedNetwork;
}

export default globalSetup;
