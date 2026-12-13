const { expect } = require('@playwright/test');

async function login(page, email, password) {
  await page.goto('/login');
  await page.locator('input[name="email"]').fill(email);
  await page.locator('input[name="password"]').fill(password);
  await page.getByRole('button', { name: 'Iniciar sesión' }).click();
  await expect(page).toHaveURL(/\/$/);
}

async function codeFor(request, email, kind = 'verify') {
  const response = await request.get(
    `/test/code?email=${encodeURIComponent(email)}&kind=${encodeURIComponent(kind)}`,
  );
  expect(response.ok()).toBeTruthy();
  const code = (await response.text()).trim();
  expect(code).toMatch(/^\d{6}$/);
  return code;
}

async function registerAndVerify(page, request, options = {}) {
  const {
    email,
    password = 'password123',
    role = 'student',
    firstName = 'E2E',
    secondName = '',
    firstLastName = 'User',
    secondLastName = 'Test',
    phone = '70000000',
    schoolLabel = 'Otero Ediciones',
    grade = '1primaria',
    schoolCount = 1,
    grades = ['1primaria'],
  } = options;

  await page.goto('/register');
  await page.locator('#register-first-name').fill(firstName);
  if (secondName) {
    await page.locator('#register-second-name').fill(secondName);
  }
  await page.locator('#register-first-last-name').fill(firstLastName);
  await page.locator('#register-second-last-name').fill(secondLastName);
  await page.locator('#register-email').fill(email);
  await page.locator('#register-phone').fill(phone);
  await page.locator('#register-password').fill(password);
  await page.locator('#register-password-confirm').fill(password);

  if (role === 'professor') {
    await page.locator('input[name="role"][value="professor"]').check();
    const schoolBoxes = page.locator('input[name="school_ids"]');
    for (let i = 0; i < schoolCount; i++) {
      await schoolBoxes.nth(i).check();
    }
    for (const value of grades) {
      await page.locator(`input[name="grades"][value="${value}"]`).check();
    }
  } else {
    await page.locator('input[name="role"][value="student"]').check();
    await page.locator('#register-school').selectOption({ label: schoolLabel });
    await page.locator('#register-grade').selectOption(grade);
  }

  await page.getByRole('button', { name: 'Crear cuenta y enviar código' }).click();
  await expect(page).toHaveURL(/\/verify\?email=/);

  // The code was just sent, so the resend button must respect the cooldown.
  await expect(page.getByRole('button', { name: /Reenviar en/ })).toBeDisabled();

  const code = await codeFor(request, email, 'verify');
  await page.locator('#verify-code').fill(code);
  await page.getByRole('button', { name: 'Verificar cuenta' }).click();
  await expect(page).toHaveURL(/\/$/);
}

function collectPageErrors(page) {
  const errors = [];
  page.on('pageerror', (error) => errors.push(`pageerror: ${error.message}`));
  page.on('console', (message) => {
    if (message.type() === 'error') {
      errors.push(`console: ${message.text()}`);
    }
  });
  return errors;
}

function expectNoPageErrors(errors) {
  expect(errors, errors.join('\n')).toEqual([]);
}

module.exports = {
  login,
  codeFor,
  registerAndVerify,
  collectPageErrors,
  expectNoPageErrors,
};
