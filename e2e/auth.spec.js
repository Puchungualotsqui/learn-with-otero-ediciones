const { test, expect } = require('@playwright/test');
const { login, collectPageErrors, expectNoPageErrors } = require('./helpers');

const ADMIN_PASSWORD = 'admin-test-password';

test('admin can log in and see the admin home', async ({ page }) => {
  const errors = collectPageErrors(page);

  await login(page, 'admin', ADMIN_PASSWORD);

  await expect(page.getByText('Gestión de Usuarios')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Calendario' })).toBeVisible();
  expectNoPageErrors(errors);
});

test('wrong credentials show the generic login error', async ({ page }) => {
  await page.goto('/login');
  await page.locator('input[name="username"]').fill('student1');
  await page.locator('input[name="password"]').fill('not-the-password');
  await page.getByRole('button', { name: 'Iniciar sesión' }).click();

  await expect(page.locator('#login-msg')).toContainText('incorrectos');
});

test('student cannot open admin routes', async ({ page }) => {
  await login(page, 'student1', 'password');

  const response = await page.goto('/admin');
  expect(response.status()).toBe(403);
});
