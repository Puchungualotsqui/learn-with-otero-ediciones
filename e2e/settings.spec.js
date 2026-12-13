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

  // Names require a verification code.
  await page.locator('#settings-first-name').fill('Renombrado');
  await page.locator('button[hx-post="/settings/code/name"]').click();
  await expect(page.locator('#settings-name-msg')).toContainText('enviamos un código');
  const nameCode = await codeFor(request, email, 'change');
  await page.locator('#settings-name-code').fill(nameCode);
  await page.getByRole('button', { name: 'Guardar datos' }).click();
  await expect(page).toHaveURL(/\/settings\?updated=name/);
  await expect(page.getByText('Datos personales actualizados')).toBeVisible();
  await expect(page.locator('#settings-first-name')).toHaveValue('Renombrado');

  // A password change requires a code sent to the email address.
  await page.locator('#settings-password').fill(newPassword);
  await page.locator('#settings-password-confirm').fill(newPassword);
  await page.locator('button[hx-post="/settings/code/password"]').click();
  await expect(page.locator('#settings-password-msg')).toContainText('enviamos un código');

  const code = await codeFor(request, email, 'change');
  await page.locator('#settings-password-code').fill(code);
  await page.getByRole('button', { name: 'Cambiar contraseña' }).click();
  await expect(page).toHaveURL(/\/settings\?updated=password/);
  await expect(page.getByText('Contraseña actualizada')).toBeVisible();

  // The new password now signs in.
  await login(page, email, newPassword);
  await expect(page).toHaveURL(/\/$/);

  expectNoPageErrors(errors);
});
