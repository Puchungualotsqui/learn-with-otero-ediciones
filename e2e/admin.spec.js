const { test, expect } = require('@playwright/test');
const { login, collectPageErrors, expectNoPageErrors } = require('./helpers');

const ADMIN_PASSWORD = 'admin-test-password';

test('admin create-user form has pointer cursors and creates a user', async ({ page }) => {
  const errors = collectPageErrors(page);
  const stamp = Date.now();

  await login(page, 'admin', ADMIN_PASSWORD);
  await page.goto('/admin/user/create');

  await expect(page.getByRole('heading', { name: 'Crear Usuario' })).toBeVisible();

  const role = page.locator('select[name="role"]');
  const grade = page.locator('select[name="grade"]');
  await expect(role).toHaveCSS('cursor', 'pointer');
  await expect(grade).toHaveCSS('cursor', 'pointer');
  await expect(page.getByRole('button', { name: 'Crear Usuario' })).toHaveCSS('cursor', 'pointer');

  await page.locator('input[name="first_name"]').fill('E2E');
  await page.locator('input[name="last_name"]').fill(`User${stamp}`);
  await page.locator('input[name="school"]').fill('E2E School');
  await page.locator('input[name="email"]').fill(`e2e${stamp}@example.com`);
  await page.locator('input[name="phone"]').fill('70000000');
  await role.selectOption('student');
  await grade.selectOption('1primaria');

  await page.getByRole('button', { name: 'Crear Usuario' }).click();
  await expect(page.getByText(/Usuario creado correctamente/)).toBeVisible();
  expectNoPageErrors(errors);
});

test('admin can create a class', async ({ page }) => {
  const errors = collectPageErrors(page);
  const stamp = Date.now();

  await login(page, 'admin', ADMIN_PASSWORD);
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
