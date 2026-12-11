import os from 'node:os';
import { chromeLauncher } from '@web/test-runner-chrome';
import { esbuildPlugin } from '@web/dev-server-esbuild';
import { summaryReporter } from '@web/test-runner';

const chromiumPath = process.env.CHROMIUM_BIN;
const ciCoverage = Boolean(process.env.CI_COVERAGE);
const defaultConcurrency = Math.max(2, Math.min(os.cpus().length, 6));
const concurrency = Number(process.env.WTR_CONCURRENCY ?? defaultConcurrency);
console.log('WTR Config - CHROMIUM_BIN:', chromiumPath);
console.log('WTR Config - Coverage enabled:', ciCoverage);
console.log('WTR Config - Concurrency:', concurrency);

export default {
  files: ['./{web-components,services,openui-lang,utils,page-import}/**/*.test.ts'],
  concurrency,
  base: '/static/js/',
  nodeResolve: true,
  reporters: [summaryReporter()],
  browsers: [
    chromeLauncher({
      createPage: async ({ browser }) => {
        // Give each concurrent test page its own isolated BrowserContext
        // (isolated localStorage/cookies/focus) so parallel test files never
        // leak state or interfere with one another.
        const context = await browser.createBrowserContext();
        return context.newPage();
      },
      launchOptions: {
        executablePath: chromiumPath,
        timeout: 120000,
        args: [
          '--no-sandbox',
          '--disable-dev-shm-usage',
          '--disable-background-timer-throttling',
          '--disable-backgrounding-occluded-windows',
          '--disable-renderer-backgrounding',
        ],
      },
    }),
  ],
  plugins: [
    esbuildPlugin({
      ts: true,
      target: 'es2020',
      tsconfig: './tsconfig.json',
    }),
  ],
  coverage: ciCoverage,
  coverageConfig: {
    report: true,
    reportDir: 'coverage',
    reporters: ['lcov', 'json'],
    exclude: ['node_modules/**'],
  },
  testFramework: {
    config: {
      timeout: '10000', // 10 seconds
    },
  },
  browserStartTimeout: 120000,
  testsFinishTimeout: 540000, // 9 minutes (allows coverage collection to complete within the 10-minute CI timeout),
  filterBrowserLogs(log) {
    // This is the full message that Lit logs to the console.
    const litDevModeMessage = 'Lit is in dev mode. Not recommended for production! See https://lit.dev/msg/dev-mode for more information.';
    return !log.args.some(
      arg =>
        typeof arg === 'string' && arg === litDevModeMessage,
    );
  },
};
