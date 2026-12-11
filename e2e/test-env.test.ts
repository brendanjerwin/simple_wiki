import { describe, expect, it } from 'bun:test';
import path from 'node:path';
import {
  DEFAULT_E2E_DATA_DIR,
  DEFAULT_E2E_PORT,
  DEFAULT_E2E_TLS_PORT_OFFSET,
  getTestDataDirName,
  getTestDataDirPath,
  getWebServerPort,
  getWebServerTlsPort,
} from './test-env';

describe('e2e test-env', () => {
  describe('getWebServerPort', () => {
    it('should return default port when SW_E2E_PORT is unset', () => {
      expect(getWebServerPort({})).toBe(DEFAULT_E2E_PORT);
    });

    it('should return parsed port when SW_E2E_PORT is valid', () => {
      expect(getWebServerPort({ SW_E2E_PORT: '8107' })).toBe(8107);
    });

    it('should throw when SW_E2E_PORT is invalid', () => {
      expect(() => getWebServerPort({ SW_E2E_PORT: 'abc' })).toThrow('Invalid SW_E2E_PORT');
    });
  });

  describe('getWebServerTlsPort', () => {
    it('should derive TLS port from HTTP port when unset', () => {
      expect(getWebServerTlsPort({ SW_E2E_PORT: '8107' })).toBe(8107 + DEFAULT_E2E_TLS_PORT_OFFSET);
    });

    it('should return explicit SW_E2E_TLS_PORT when set', () => {
      expect(getWebServerTlsPort({ SW_E2E_TLS_PORT: '19000' })).toBe(19000);
    });
  });

  describe('getTestDataDirName', () => {
    it('should return default test-data when unset', () => {
      expect(getTestDataDirName({})).toBe(DEFAULT_E2E_DATA_DIR);
    });

    it('should return custom directory name when valid', () => {
      expect(getTestDataDirName({ SW_E2E_DATA_DIR: 'test-data-e2e-table' })).toBe('test-data-e2e-table');
    });

    it('should reject path traversal', () => {
      expect(() => getTestDataDirName({ SW_E2E_DATA_DIR: '../escape' })).toThrow('Invalid SW_E2E_DATA_DIR');
    });
  });

  describe('getTestDataDirPath', () => {
    it('should join e2eDir with resolved directory name', () => {
      expect(getTestDataDirPath('/repo/e2e', { SW_E2E_DATA_DIR: 'test-data-e2e-chat' })).toBe(
        path.join('/repo/e2e', 'test-data-e2e-chat'),
      );
    });
  });
});
