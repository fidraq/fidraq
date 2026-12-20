import { Environment, GatewayService } from '@fidraq/proto/fidraq/dashboard/gateway/v1/gateway_pb';
import { dashboard, sandboxMerchant } from './fidraq';

const credentials = ['KHAZINA_TEST_MPGS_BASE_URL', 'KHAZINA_TEST_MPGS_MERCHANT_ID', 'KHAZINA_TEST_MPGS_API_PASSWORD', 'KHAZINA_TEST_MPGS_NOTIFICATION_SECRET'] as const;

export async function connectSandboxGateway() {
  const [baseUrl, merchantId, password, notificationSecret] = credentials.map((name) => process.env[name]);
  for (const name of credentials) {
    delete process.env[name];
  }
  if (!baseUrl || !merchantId || !password || !notificationSecret) {
    throw new Error('the e2e tests pay through the MPGS sandbox: set KHAZINA_TEST_MPGS_* in mise.local.toml (mise run setup creates it)');
  }
  const merchant = await sandboxMerchant();
  const gateways = dashboard(GatewayService, merchant.token);
  const connected = await gateways.createGateway({
    accountId: merchant.accountId,
    environment: Environment.TEST,
    displayName: 'Credimax sandbox',
    credentials: { case: 'mpgs', value: { host: baseUrl.replace(/^https:\/\//, '').replace(/\/$/, ''), merchantId, password } },
  });
  await gateways.activateGateway({ gatewayId: connected.id });
  await gateways.setGatewayNotificationSecret({ gatewayId: connected.id, notificationSecret });
}
