import path from 'node:path';

export const DEFAULT_E2E_PORT = 8090;
export const DEFAULT_E2E_TLS_PORT_OFFSET = 10002;
export const DEFAULT_E2E_DATA_DIR = 'test-data';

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
  if (raw.includes('..') || path.isAbsolute(raw) || raw.includes('/') || raw.includes('\\')) {
    throw new Error(`Invalid SW_E2E_DATA_DIR: "${raw}" (must be a single directory name under e2e/)`);
  }
  return raw;
}

export function getTestDataDirPath(e2eDir: string, env: NodeJS.ProcessEnv = process.env): string {
  if (!e2eDir) {
    throw new Error('e2eDir is required');
  }
  return path.join(e2eDir, getTestDataDirName(env));
}
