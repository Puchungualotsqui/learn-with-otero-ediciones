const { test, expect } = require('@playwright/test');
const {
  login,
  codeFor,
  registerAndVerify,
  collectPageErrors,
  expectNoPageErrors,
} = require('./helpers');

const ADMIN_EMAIL = 'otero_ediciones@gmail.com';
const ADMIN_PASSWORD = 'admin-test-password';

test('admin can log in and see the admin home', async ({ page }) => {
  const errors = collectPageErrors(page);

  await login(page, ADMIN_EMAIL, ADMIN_PASSWORD);

  await expect(page.getByText('Gestión de Usuarios')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Calendario' })).toBeVisible();
  expectNoPageErrors(errors);
});

test('admin can log in with the bare username admin', async ({ page }) => {
  const errors = collectPageErrors(page);

  await login(page, 'admin', ADMIN_PASSWORD);

  await expect(page.getByText('Gestión de Usuarios')).toBeVisible();
  expectNoPageErrors(errors);
});

test('wrong credentials show the generic login error', async ({ page }) => {
  await page.goto('/login');
  await page.locator('input[name="email"]').fill('student1@example.com');
  await page.locator('input[name="password"]').fill('not-the-password');
  await page.getByRole('button', { name: 'Iniciar sesión' }).click();

  await expect(page.locator('#login-msg')).toContainText('incorrectos');
});

test('student cannot open admin routes', async ({ page }) => {
  await login(page, 'student1@example.com', 'password');

  const response = await page.goto('/admin');
  expect(response.status()).toBe(403);
});

test('a new user can register, verify the email and reach the home page', async ({ page, request }) => {
  const errors = collectPageErrors(page);
  const stamp = Date.now();
  const email = `student${stamp}@example.com`;

  await registerAndVerify(page, request, {
    email,
    firstName: 'Nueva',
    secondName: 'Alumna',
    firstLastName: 'E2E',
    secondLastName: 'Registro',
  });

  await expect(page.getByRole('button', { name: 'Cerrar sesión' })).toBeVisible();
  expectNoPageErrors(errors);
});

test('a professor can register with several schools and grades', async ({ page, request }) => {
  const errors = collectPageErrors(page);
  const stamp = Date.now();
  const email = `professor${stamp}@example.com`;

  await registerAndVerify(page, request, {
    email,
    role: 'professor',
    firstName: 'Profesor',
    firstLastName: 'E2E',
    secondLastName: 'Multi',
    schoolCount: 1,
    grades: ['1primaria', '2primaria'],
  });

  await expect(page.getByRole('button', { name: 'Cerrar sesión' })).toBeVisible();
  expectNoPageErrors(errors);
});

test('a user can reset the password with a code sent by email', async ({ page, request }) => {
  const stamp = Date.now();
  const email = `reset${stamp}@example.com`;
  const oldPassword = 'old-password';
  const newPassword = 'new-password-123';

  await registerAndVerify(page, request, { email, password: oldPassword });

  await page.goto('/forgot-password');
  await page.locator('#forgot-email').fill(email);
  await page.getByRole('button', { name: 'Enviar código' }).click();
  await expect(page.locator('#forgot-msg')).toContainText('Si el correo está registrado');

  const code = await codeFor(request, email, 'reset');
  await page.goto(`/reset-password?email=${encodeURIComponent(email)}`);
  await expect(page.getByRole('button', { name: /Reenviar en/ })).toBeDisabled();
  await page.locator('#reset-code').fill(code);
  await page.locator('#reset-password').fill(newPassword);
  await page.locator('#reset-password-confirm').fill(newPassword);
  await page.getByRole('button', { name: 'Guardar nueva contraseña' }).click();

  await expect(page).toHaveURL(/\/login\?reset=1/);
  await expect(page.getByText('Tu contraseña fue actualizada')).toBeVisible();
  await login(page, email, newPassword);
});

test('registration password fields toggle visibility independently', async ({ page }) => {
  await page.goto('/register');

  const password = page.locator('#register-password');
  const confirm = page.locator('#register-password-confirm');
  await password.fill('password123');
  await confirm.fill('password123');

  const toggles = page.getByRole('button', { name: 'Mostrar u ocultar contraseña' });
  await expect(toggles).toHaveCount(2);

  await expect(password).toHaveAttribute('type', 'password');
  await expect(confirm).toHaveAttribute('type', 'password');

  await toggles.nth(0).click();
  await expect(password).toHaveAttribute('type', 'text');
  await expect(confirm).toHaveAttribute('type', 'password');

  await toggles.nth(1).click();
  await expect(password).toHaveAttribute('type', 'text');
  await expect(confirm).toHaveAttribute('type', 'text');
});
