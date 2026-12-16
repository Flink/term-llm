// Invoked only by TestMCPDemoChromium (one temporary Bridge and fake issuer).
const { chromium } = require('../../../../frontend/node_modules/playwright');
const assert = require('node:assert/strict');
const { mkdir } = require('node:fs/promises');
const path = require('node:path');
const bridge = 'https://bridge.example.com';
const issuer = 'https://identity.example.org';
const { DEMO_BRIDGE, DEMO_ISSUER, DEMO_ADMIN, DEMO_SPKI, CHROME_PATH } = process.env;
const mode = process.env.DEMO_MODE;
let step = 'start';
let lastStatus;
(async () => {
  for (const address of [DEMO_BRIDGE, DEMO_ISSUER]) assert.match(address, /^127\.0\.0\.1:\d+$/);
  assert.match(DEMO_ADMIN, /^[0-9a-f]{64}$/);
  step = 'Chromium launch';
  const browser = await chromium.launch({
    executablePath: CHROME_PATH || '/usr/bin/chromium',
    args: [
      '--disable-background-networking',
      '--disable-dev-shm-usage',
      '--no-proxy-server',
      `--ignore-certificate-errors-spki-list=${DEMO_SPKI}`,
      `--host-resolver-rules=MAP bridge.example.com ${DEMO_BRIDGE},MAP identity.example.org ${DEMO_ISSUER},MAP * ~NOTFOUND`,
    ],
  });
  try {
    const ctx = await browser.newContext({ serviceWorkers: 'block' });
    let failed = false;
    const pages = [];
    ctx.on('response', (res) => {
      if (!res.request().isNavigationRequest()) return;
      const url = new URL(res.url());
      const safePath = url.pathname.replace(
        /^\/_proxy\/mcp\/[^/]+\/callback$/,
        '/_proxy/mcp/:registration/callback',
      );
      pages.push([url.origin + safePath, res.status()]);
    });
    ctx.on('page', (page) =>
      page.on('pageerror', () => {
        failed = true;
      }),
    );
    ctx.on('response', (res) => {
      lastStatus = res.status();
    });
    await ctx.route('**/*', (route) => {
      const req = route.request();
      const url = new URL(req.url());
      if (mode === 'gateway' && url.origin === bridge && url.pathname.startsWith('/_proxy/api/')) {
        return route.continue({
          headers: { ...req.headers(), authorization: `Bearer ${DEMO_ADMIN}` },
        });
      }
      if (url.origin === bridge || (url.origin === issuer && url.pathname === '/authorize'))
        return route.continue();
      failed = true;
      return route.abort();
    });
    const page = await ctx.newPage();
    page.setDefaultTimeout(8000);
    const captures = mode === 'gateway' && process.env.MCP_DEMO_SCREENSHOTS === '1';
    const dir = path.resolve(__dirname, '../../../../tmp/mcp-demo');
    if (captures) await mkdir(dir, { recursive: true });
    const evidence = async (name) => {
      step = `layout ${name}`;
      for (const [width, height] of [
        [1280, 900],
        [390, 844],
      ]) {
        await page.setViewportSize({ width, height });
        await page.evaluate(() => document.fonts.ready);
        const scrollWidth = await page.evaluate(() => document.documentElement.scrollWidth);
        console.log(`${name}: viewport ${width}x${height}, page width ${scrollWidth}`);
        assert.ok(scrollWidth <= width + 1);
        if (captures) {
          // Never capture the password entry, authorization URL, or show-once token.
          assert.equal(
            await page
              .locator('input[type=password]:visible')
              .evaluateAll((els) => els.some((el) => el.value !== '')),
            false,
          );
          assert.equal(await page.getByLabel('Bearer token (raw)').count(), 0);
          await page.screenshot({
            path: path.join(dir, `${name}-${width}.png`),
            fullPage: true,
            animations: 'disabled',
          });
        }
      }
      await page.setViewportSize({ width: 1280, height: 900 });
    };
    const click = async (name) => {
      step = String(name);
      await page.getByRole('button', { name, exact: true }).click();
    };
    if (mode === 'passkey') {
      const cdp = await ctx.newCDPSession(page);
      await cdp.send('WebAuthn.enable');
      await cdp.send('WebAuthn.addVirtualAuthenticator', {
        options: {
          protocol: 'ctap2',
          transport: 'internal',
          hasResidentKey: true,
          hasUserVerification: true,
          isUserVerified: true,
          automaticPresenceSimulation: true,
        },
      });
    }
    step = 'admin';
    await page.goto(bridge + '/_proxy/?tab=routes');
    if (mode === 'cookie') {
      await page.getByLabel(/Administrator token/).fill(DEMO_ADMIN);
      await click('Sign in');
    } else if (mode === 'passkey') {
      await page.getByLabel(/Bootstrap token/).fill(process.env.DEMO_BOOTSTRAP);
      await page.getByLabel(/Passkey name/).fill('Disposable test passkey');
      await click('Create first passkey');
    }
    await click('Add provider');
    await evidence('00-picker');
    await page.waitForFunction(
      () => {
        const box = (name) =>
          document.querySelector(`[data-family="${name}"]`).getBoundingClientRect();
        const inference = box('inference'),
          classification = box('classification'),
          mcp = box('mcp');
        return (
          mcp.left === classification.left &&
          mcp.left > inference.left &&
          mcp.top < inference.bottom &&
          mcp.top >= classification.bottom &&
          mcp.top < classification.bottom + 22
        );
      },
      null,
      { timeout: 3000 },
    );
    await page.getByLabel('Search providers').fill('mcp');
    await click(/Remote MCP server/);
    await page.getByLabel(/Server URL/).fill('https://library.example.net/workspaces/a/mcp');
    await evidence('01-draft');
    await click('Check and save draft');
    await page.getByLabel('Client secret', { exact: true }).waitFor();
    await evidence('02-registration');
    await page.getByLabel(/Client ID/).fill('sample-app');
    await page.getByLabel('Client secret', { exact: true }).fill('sample-secret');
    await click('Save server');
    if (mode === 'cookie')
      await page.evaluate(() => {
        window.open = () => null;
      });
    await click('Sign in');
    if (mode === 'cookie') {
      await page.getByRole('link', { name: 'Continue in this browser' }).click();
      await page.getByRole('link', { name: 'Return to Providers' }).click();
    }
    step = 'OAuth callback and review';
    await page.getByLabel(/Label for this sign-in/).fill('Disposable account');
    await evidence('03-review');
    assert.equal(await page.getByRole('button', { name: 'Sign in', exact: true }).count(), 0);
    await click('Use this sign-in');
    await click('Create dedicated client');
    await page.getByLabel('Client name').fill('Browser reader');
    await evidence('04-approval');
    await click('Create and approve');
    // Use a disposable clipboard in this page; never write the token to the
    // host clipboard or send it to the test logger. Exercise the copied values
    // against a real, caller-authenticated endpoint, not just the admin test.
    await page.getByLabel('Bearer token (raw)').waitFor();
    await page.evaluate(() => {
      Object.defineProperty(navigator, 'clipboard', {
        value: {
          writeText: async (text) => {
            window.demoCopy = text;
          },
        },
      });
    });
    for (const button of ['Copy bearer token', 'Copy Authorization header']) {
      await click(button);
      const allowed = await page.evaluate(async (header) => {
        const copied = window.demoCopy;
        delete window.demoCopy;
        if (!copied || (header && !copied.startsWith('Authorization: Bearer '))) return false;
        const authorization = header ? copied.slice('Authorization: '.length) : 'Bearer ' + copied;
        const response = await fetch('/_proxy/client/v1/whoami', { headers: { authorization } });
        return (
          response.ok &&
          (await response.json()).routes.some((r) => r.local_prefix === '/mcp/library/')
        );
      }, button === 'Copy Authorization header');
      assert.equal(allowed, true);
    }
    await page.getByLabel('I saved this client token').check();
    await click('Done');
    await page.getByRole('tab', { name: 'Client config', selected: true }).waitFor();
    await page
      .getByText(bridge + '/mcp/library/', { exact: true })
      .first()
      .waitFor();
    await evidence('05-client');
    await page.getByRole('tab', { name: 'Test', exact: true }).click();
    await click('Test connection');
    await page.getByText('read_sample', { exact: true }).waitFor();
    await evidence('06-tools');
    const expected = [
      [bridge + '/_proxy/', 200],
      [issuer + '/authorize', 303],
      [bridge + '/_proxy/mcp/:registration/callback', 303],
      [bridge + '/_proxy/mcp/complete', 200],
    ];
    if (mode === 'cookie') expected.push([bridge + '/_proxy/', 200]);
    assert.deepEqual(pages, expected);
    for (const [url, status] of expected) console.log(`${status} ${url}`);
    assert.equal(failed, false);
    assert.equal(
      await page.evaluate(() =>
        /sample-secret|access-first|refresh-first|single-use/.test(
          JSON.stringify([localStorage, sessionStorage]),
        ),
      ),
      false,
    );
  } finally {
    await browser.close();
  }
})().catch(() => {
  // Playwright errors may include callback query parameters or page contents.
  console.error(`walkthrough failed at ${step} (last HTTP status ${lastStatus || 'none'})`);
  process.exitCode = 1;
});
