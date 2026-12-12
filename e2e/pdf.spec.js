const { test, expect } = require('@playwright/test');
const { collectPageErrors, expectNoPageErrors } = require('./helpers');

test('PDF.js 6 renders a local PDF in the browser', async ({ page }) => {
  const errors = collectPageErrors(page);

  await page.goto('/login');
  await expect(page.locator('input[name="username"]')).toBeVisible();
  await page.waitForFunction(() => typeof window.initPDFViewer === 'function');

  await page.evaluate(async () => {
    const container = document.createElement('div');
    container.id = 'pdf-pages';
    container.style.width = '600px';
    document.body.appendChild(container);
    await window.initPDFViewer('/static/watermark.pdf', 'pdf-pages');
  });

  await page.waitForFunction(
    () => document.querySelectorAll('#pdf-pages canvas').length > 0,
    undefined,
    { timeout: 15_000 },
  );

  expect(await page.locator('#pdf-pages canvas').count()).toBeGreaterThan(0);
  expectNoPageErrors(errors);
});
