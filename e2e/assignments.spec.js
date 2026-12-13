const { test, expect } = require('@playwright/test');
const { login, collectPageErrors, expectNoPageErrors } = require('./helpers');

test('professor can create an assignment and student can submit text', async ({ browser }) => {
  const stamp = Date.now();
  const title = `E2E Assignment ${stamp}`;
  const submissionText = `E2E submission ${stamp}`;

  const professorContext = await browser.newContext();
  const professorPage = await professorContext.newPage();
  const professorErrors = collectPageErrors(professorPage);

  await login(professorPage, 'prof1@example.com', 'password');
  await professorPage.getByRole('button', { name: 'Asignaciones' }).first().click();
  await expect(professorPage.locator('#assignments-list')).toBeVisible();

  await professorPage.getByRole('button', { name: /Nueva/ }).click();
  await expect(professorPage.locator('input[name="title"]')).toBeVisible();
  await professorPage.locator('input[name="title"]').fill(title);
  await professorPage.locator('textarea[name="description"]').fill('Created by Playwright');
  await expect(professorPage.getByRole('button', { name: 'Guardar cambios' })).toBeVisible();
  await professorPage.getByRole('button', { name: 'Guardar cambios' }).click();

  await expect(professorPage.getByText(title, { exact: true })).toBeVisible();
  expectNoPageErrors(professorErrors);
  await professorContext.close();

  const studentContext = await browser.newContext();
  const studentPage = await studentContext.newPage();
  const studentErrors = collectPageErrors(studentPage);

  await login(studentPage, 'student1@example.com', 'password');
  await studentPage.getByRole('button', { name: 'Asignaciones' }).first().click();
  await expect(studentPage.locator('#assignments-list')).toBeVisible();
  await studentPage.getByRole('button', { name: /Álgebra I/ }).first().click();

  const description = studentPage.locator('textarea[name="description"]');
  await expect(description).toBeVisible();
  await description.fill(submissionText);
  await studentPage.getByRole('button', { name: /Entregar tarea|Guardar cambios/ }).click();
  await expect(description).toHaveValue(submissionText);

  expectNoPageErrors(studentErrors);
  await studentContext.close();
});

test('student can open the calendar through HTMX', async ({ page }) => {
  const errors = collectPageErrors(page);

  await login(page, 'student1@example.com', 'password');
  await page.getByRole('button', { name: 'Calendario' }).click();
  await expect(page.locator('#calendar-wrapper')).toBeVisible();
  expectNoPageErrors(errors);
});
