import { defineConfig, devices } from '@playwright/test';

export default defineConfig({
  testDir: './tests',
  fullyParallel: false,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 2 : 0,
  // All workers share one local SQLite database (and one webServer), so run
  // serially both locally and in CI to avoid cross-test races and flaky failures.
  workers: 1,
  reporter: 'html',
  use: {
    baseURL: process.env.PLAYWRIGHT_BASE_URL || 'http://127.0.0.1:8080',
    trace: 'on-first-retry',
  },
  projects: [
    {
      name: 'chromium-desktop',
      use: { ...devices['Desktop Chrome'] },
    },
    {
      name: 'firefox-desktop',
      use: { ...devices['Desktop Firefox'] },
    },
    ...(process.env.PLAYWRIGHT_INTEGRATION
      ? [
          {
            name: 'integration',
            use: { baseURL: process.env.PLAYWRIGHT_BASE_URL || 'http://127.0.0.1:8080' },
            testDir: './tests',
          } as const,
        ]
      : []),
  ],
  webServer: {
    command: 'rm -rf data && LEDIT_AUTH_DISABLE=true ./ledit',
    url: process.env.PLAYWRIGHT_BASE_URL || 'http://127.0.0.1:8080',
    reuseExistingServer: !process.env.CI,
  },
});
