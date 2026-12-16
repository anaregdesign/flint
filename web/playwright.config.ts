import { defineConfig } from "@playwright/test";

const integrated = process.env.FLINT_E2E_REAL === "1";
const baseURL = "https://localhost:48572";

export default defineConfig({
  testDir: "e2e",
  testMatch: integrated ? "integrated.spec.ts" : "browser.spec.ts",
  use: { browserName: "chromium", baseURL, ignoreHTTPSErrors: integrated },
  webServer: integrated ? {
    cwd: "../server",
    command: "go test -count=1 -timeout=5m -run '^TestBrowserServer$' ./internal/httpserver",
    env: { FLINT_BROWSER_TEST: "1" },
    url: baseURL + "/login",
    ignoreHTTPSErrors: true,
    timeout: 120_000,
  } : undefined,
});
