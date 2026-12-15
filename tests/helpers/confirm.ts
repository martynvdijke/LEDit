import type { Locator, Page } from '@playwright/test';

/** Click a destructive control and accept the shared confirmation dialog. */
export async function clickConfirm(page: Page, locator: Locator): Promise<void> {
  await locator.click();
  await page.locator('dialog.confirm-dialog[open] [data-confirm-accept]').click();
}
