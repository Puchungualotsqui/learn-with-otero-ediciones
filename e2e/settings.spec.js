const { test, expect } = require('@playwright/test');
const {
  login,
  codeFor,
  registerAndVerify,
  collectPageErrors,
  expectNoPageErrors,
} = require('./helpers');

test('a student can update their profile and password from settings', async ({ page, request }) => {
  const errors = collectPageErrors(page);
  const email = `settings-${Date.now()}@example.com`;
  const oldPassword = 'oldpass123';
  const newPassword = 'newpass123';

  await registerAndVerify(page, request, { email, password: oldPassword });

  await page.getByRole('link', { name: 'Configuración' }).click();
  await expect(page).toHaveURL(/\/settings/);
  await expect(page.getByRole('heading', { name: 'Configuración de la cuenta' })).toBeVisible();

  // The page background must cover the viewport even after scrolling a long page.
  await page.evaluate(() => window.scrollTo(0, document.body.scrollHeight));
  const background = await page.evaluate(() => {
    const el = document.getElementById('page-background');
    if (!el) return null;
    const rect = el.getBoundingClientRect();
    return { position: getComputedStyle(el).position, top: Math.round(rect.top), height: Math.round(rect.height), viewport: window.innerHeight };
  });
  expect(background).not.toBeNull();
  expect(background.position).toBe('fixed');
  expect(background.top).toBe(0);
  expect(background.height).toBeGreaterThanOrEqual(background.viewport - 1);
  await page.evaluate(() => window.scrollTo(0, 0));

  // "Guardar" activates only after a change, then opens the code modal.
  const nameSave = page.locator('button[hx-post="/settings/code/name"]');
  await expect(nameSave).toBeDisabled();
  await page.locator('#settings-first-name').fill('Renombrado');
  await expect(nameSave).toBeEnabled();
  await nameSave.click();

  await expect(page.locator('#settings-name-status')).toContainText('enviamos un código');
  const nameCode = await codeFor(request, email, 'change');
  await page.locator('#settings-name-code').fill(nameCode);
  await page.locator('button[hx-post="/settings/name"]').click();

  await expect(page).toHaveURL(/\/settings\?updated=name/);
  await expect(page.getByText('Datos personales actualizados')).toBeVisible();
  await expect(page.locator('#settings-first-name')).toHaveValue('Renombrado');

  // Password uses the same Guardar -> modal -> code workflow.
  const passwordSave = page.locator('button[hx-post="/settings/code/password"]');
  await expect(passwordSave).toBeDisabled();
  await page.locator('#settings-password').fill(newPassword);
  await page.locator('#settings-password-confirm').fill(newPassword);
  await expect(passwordSave).toBeEnabled();
  await passwordSave.click();

  await expect(page.locator('#settings-password-status')).toContainText('enviamos un código');
  const passwordCode = await codeFor(request, email, 'change');
  await page.locator('#settings-password-code').fill(passwordCode);
  await page.locator('button[hx-post="/settings/password"]').click();

  await expect(page).toHaveURL(/\/settings\?updated=password/);
  await expect(page.getByText('Contraseña actualizada')).toBeVisible();

  // The new password now signs in.
  await login(page, email, newPassword);
  await expect(page).toHaveURL(/\/$/);

  expectNoPageErrors(errors);
});
