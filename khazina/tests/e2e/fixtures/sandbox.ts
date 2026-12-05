import { call, sandboxMerchant } from './fidraq';

const credentials = ['KHAZINA_TEST_MPGS_BASE_URL', 'KHAZINA_TEST_MPGS_MERCHANT_ID', 'KHAZINA_TEST_MPGS_API_PASSWORD'] as const;

export async function connectSandboxGateway() {
  const [baseUrl, merchantId, password] = credentials.map((name) => process.env[name]);
  for (const name of credentials) {
    delete process.env[name];
  }
  if (!baseUrl || !merchantId || !password) {
    throw new Error('the e2e tests pay through the MPGS sandbox: set KHAZINA_TEST_MPGS_* in mise.local.toml (mise run setup creates it)');
  }
  const merchant = await sandboxMerchant();
  const connected = await call<{ id: string }>('fidraq.dashboard.gateway.v1.GatewayService/CreateGateway', {
    accountId: merchant.accountId,
    environment: 'ENVIRONMENT_SANDBOX',
    displayName: 'Credimax sandbox',
    mpgs: { host: baseUrl.replace(/^https:\/\//, '').replace(/\/$/, ''), merchantId, password },
  }, merchant.token);
  await call('fidraq.dashboard.gateway.v1.GatewayService/ActivateGateway', { gatewayId: connected.id }, merchant.token);
}
