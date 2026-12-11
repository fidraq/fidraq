import crypto from 'crypto';

export const DB_CONFIG = {
  host: 'db',
  port: 5432,
  database: 'paydb_test',
  user: 'test',
  password: 'test',
} as const;

export const TUNNEL_TIMEOUT_MS = 30000;
export const HEALTH_CHECK_TIMEOUT_MS = 60000;

export function generateTestEncryptionKey(): string {
  const key = crypto.randomBytes(32);
  return key.toString('base64');
}
