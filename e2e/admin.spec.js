const { test, expect } = require('@playwright/test');
const { login, collectPageErrors, expectNoPageErrors } = require('./helpers');

const ADMIN_EMAIL = 'otero_ediciones@gmail.com';
const ADMIN_PASSWORD = 'admin-test-password';

test('admin can manage the school list', async ({ page }) => {
  const errors = collectPageErrors(page);
  const stamp = Date.now();
  const name = `E2E School ${stamp}`;

  await login(page, ADMIN_EMAIL, ADMIN_PASSWORD);
  await page.goto('/admin/school/manage');

  await expect(page.getByRole('heading', { name: 'Administrar colegios' })).toBeVisible();

  await page.locator('input[x-model="newName"]').fill(name);
  await page.getByRole('button', { name: 'Agregar', exact: true }).click();
  await page.getByRole('button', { name: 'Guardar cambios' }).click();

  await expect(page.getByText(/Colegios actualizados/)).toBeVisible();
  const createdInput = page.locator('#school-manager-wrapper table input[type="text"]').first();
  await expect(createdInput).toHaveValue(name);
  expectNoPageErrors(errors);
});

test('admin user creation is not available from the panel', async ({ page }) => {
  await login(page, ADMIN_EMAIL, ADMIN_PASSWORD);

  const response = await page.goto('/admin/user/create');
  expect(response.status()).toBe(404);
});

test('admin can create a class', async ({ page }) => {
  const errors = collectPageErrors(page);
  const stamp = Date.now();

  await login(page, ADMIN_EMAIL, ADMIN_PASSWORD);
  await page.goto('/admin/class/create');

  await expect(page.getByRole('heading', { name: 'Crear Clase' })).toBeVisible();
  await page.locator('input[name="name"]').fill(`E2E Class ${stamp}`);
  await page.locator('textarea[name="description"]').fill('Browser test class');
  await page.locator('select[name="subject"]').selectOption('literatura');
  await page.locator('select[name="grade"]').selectOption('1primaria');

  await page.getByRole('button', { name: 'Crear Clase' }).click();
  await expect(page.getByText(/Clase creada correctamente/)).toBeVisible();
  expectNoPageErrors(errors);
});
