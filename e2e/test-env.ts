import path from 'node:path';

export const DEFAULT_E2E_PORT = 8090;
export const DEFAULT_E2E_TLS_PORT_OFFSET = 10002;
export const DEFAULT_E2E_DATA_DIR = 'test-data';

const SAFE_DATA_DIR_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._-]*$/;

function assertValidPort(port: number, label: string): number {
  if (!Number.isInteger(port) || port < 1024 || port > 65535) {
    throw new Error(`Invalid ${label}: "${port}" (must be an integer between 1024 and 65535)`);
  }
  return port;
}

function validateDataDirName(raw: string): string {
  if (raw.includes('..') || !SAFE_DATA_DIR_PATTERN.test(raw)) {
    throw new Error(`Invalid SW_E2E_DATA_DIR: "${raw}" (must be a single safe directory name under e2e/)`);
  }
  return raw;
}

export function getWebServerPort(env: NodeJS.ProcessEnv = process.env): number {
  const raw = env.SW_E2E_PORT;
  if (!raw) {
    return DEFAULT_E2E_PORT;
  }
  const parsed = Number(raw);
  if (!Number.isInteger(parsed) || parsed < 1024 || parsed > 65535) {
    throw new Error(`Invalid SW_E2E_PORT: "${raw}" (must be an integer between 1024 and 65535)`);
  }
  return parsed;
}

export function getWebServerTlsPort(env: NodeJS.ProcessEnv = process.env): number {
  const raw = env.SW_E2E_TLS_PORT;
  if (!raw) {
    return getWebServerPort(env) + DEFAULT_E2E_TLS_PORT_OFFSET;
  }
  const parsed = Number(raw);
  if (!Number.isInteger(parsed) || parsed < 1024 || parsed > 65535) {
    throw new Error(`Invalid SW_E2E_TLS_PORT: "${raw}" (must be an integer between 1024 and 65535)`);
  }
  return parsed;
}

export function getTestDataDirName(env: NodeJS.ProcessEnv = process.env): string {
  const raw = env.SW_E2E_DATA_DIR?.trim();
  if (!raw) {
    return DEFAULT_E2E_DATA_DIR;
  }
  return validateDataDirName(raw);
}

export function getTestDataDirPath(e2eDir: string, env: NodeJS.ProcessEnv = process.env): string {
  if (!e2eDir) {
    throw new Error('e2eDir is required');
  }
  return path.join(e2eDir, getTestDataDirName(env));
}

export function buildWebServerCommand(
  port: number,
  tlsPort: number,
  dataDirName: string,
): string {
  const validPort = assertValidPort(port, 'port');
  const validTlsPort = assertValidPort(tlsPort, 'TLS port');
  const validDir = validateDataDirName(dataDirName);
  const dataPath = `e2e/${validDir}`;
  return `cd .. && rm -rf "${dataPath}" && mkdir -p "${dataPath}" && exec ./simple_wiki-linux-amd64 --port ${validPort} --tls-port ${validTlsPort} --data "${dataPath}" --debug --chat-persona "" --trust-test-identity-headers`;
}
