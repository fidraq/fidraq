import './fixtures/types';
import path from 'path';
import { PostgreSqlContainer } from '@testcontainers/postgresql';
import { GenericContainer, Network, Wait } from 'testcontainers';
import { DB_CONFIG, generateTestEncryptionKey, generateTestJWTKey } from './fixtures/config';
import { startTunnel } from './fixtures/tunnel';
import { waitForHealthCheck } from './fixtures/health';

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
  const payContainer = await payImage
    .withNetwork(sharedNetwork)
    .withCommand(['/main'])
    .withEnvironment({
      DATABASE_URL: containerDatabaseUrl,
      PORT: payPort.toString(),
      ENCRYPTION_KEY: encryptionKey,
      JWT_PRIVATE_KEY: jwtKey,
      EMAILER: 'stdout',
      DASHBOARD_URL: 'http://localhost:5173',
    })
    .withExposedPorts(payPort)
    .withWaitStrategy(Wait.forHttp('/health', payPort))
    .start();

  console.log('📝 Streaming backend logs...');
  const stream = await payContainer.logs();
  stream.on('data', (line) => {
    console.log(`[BACKEND]: ${line}`);
  });

  const localPort = payContainer.getMappedPort(payPort);

  console.log('🚇 Starting ephemeral tunnel...');
  const { process: tunnelProcess, publicUrl } = await startTunnel(localPort);

  console.log(`✅ App is live at: ${publicUrl}`);

  // TODO: see if this is needed later, but for now it causes issues more than it solves
  //await waitForHealthCheck(`${publicUrl}/health`, 60_000);

  process.env.KHAZINA_TEST_ENCRYPTION_KEY = encryptionKey;
  process.env.KHAZINA_TEST_DATABASE_URL = databaseUrl;
  process.env.KHAZINA_TEST_BASE_URL = publicUrl;

  globalThis.pgContainer = pgContainer;
  globalThis.payContainer = payContainer;
  globalThis.sharedNetwork = sharedNetwork;
  globalThis.tunnelProcess = tunnelProcess;
}

export default globalSetup;
