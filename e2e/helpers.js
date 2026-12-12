const { expect } = require('@playwright/test');

async function login(page, username, password) {
  await page.goto('/login');
  await page.locator('input[name="username"]').fill(username);
  await page.locator('input[name="password"]').fill(password);
  await page.getByRole('button', { name: 'Iniciar sesión' }).click();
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

module.exports = { login, collectPageErrors, expectNoPageErrors };
