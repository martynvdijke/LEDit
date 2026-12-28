import { test, expect } from './fixtures';
import type { Page } from '@playwright/test';

async function expectNoUnlabeledFormControls(page: Page): Promise<void> {
  const unlabeled = await page.evaluate(() => {
    const inputs = [...document.querySelectorAll(
      'input:not([type=hidden]):not([type=submit]):not([type=button]):not([type=checkbox]):not([type=radio]), select, textarea',
    )] as Array<HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement>;
    const missing: string[] = [];
    for (const el of inputs) {
      let labelled = el.getAttribute('aria-label') || el.getAttribute('aria-labelledby');
      if (!labelled && el.id) {
        const label = document.querySelector(`label[for="${CSS.escape(el.id)}"]`);
        if (label && label.textContent?.trim()) labelled = label.textContent.trim();
      }
      if (!labelled) {
        const parent = el.closest('label');
        if (parent && parent.textContent?.trim()) labelled = parent.textContent.trim();
      }
      if (!labelled) {
        const prev = el.previousElementSibling;
        if (prev && prev.tagName === 'LABEL' && prev.textContent?.trim()) labelled = prev.textContent.trim();
      }
      if (!labelled) missing.push((el.getAttribute('name') || el.id || el.tagName) + ':' + (el.getAttribute('placeholder') || '').slice(0, 30));
    }
    return missing;
  });
  expect(unlabeled).toEqual([]);
}

test.describe('UI/UX regressions', () => {
  test('effect editor loads with descriptors and no JS errors', async ({ page }) => {
    const errors: string[] = [];
    page.on('pageerror', (err) => errors.push(err.message));

    await page.goto('/admin/effects/new');
    await expect(page.locator('form[data-effect-editor]')).toBeVisible();
    await expect(page.locator('#effect')).toBeVisible();

    const descriptors = await page.evaluate(() => {
      const w = window as unknown as { EFFECT_DESCRIPTORS?: unknown };
      return Array.isArray(w.EFFECT_DESCRIPTORS) ? w.EFFECT_DESCRIPTORS.length : -1;
    });
    expect(descriptors).toBeGreaterThan(0);
    expect(errors).toEqual([]);
  });

  const catalogPages = [
    '/admin/mqtt',
    '/admin/telegram',
    '/admin/plugins/catalog',
    '/admin/artifacts/catalog',
  ];

  for (const path of catalogPages) {
    test(`no horizontal overflow at desktop for ${path}`, async ({ page }) => {
      await page.setViewportSize({ width: 1440, height: 900 });
      await page.goto(path);
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
      expect(overflow).toBeLessThanOrEqual(2);
    });

    test(`no horizontal overflow at mobile for ${path}`, async ({ page }) => {
      await page.setViewportSize({ width: 390, height: 844 });
      await page.goto(path);
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
      expect(overflow).toBeLessThanOrEqual(2);
    });
  }

  test('device form static fields have accessible labels', async ({ page }) => {
    await page.goto('/admin/devices/new');
    await expect(page.getByLabel('Content', { exact: true })).toBeVisible();
    await page.getByLabel('Content', { exact: true }).selectOption('playlist');
    await expect(page.getByLabel('Playlist', { exact: true })).toBeVisible();
    await expect(page.getByLabel(/Idle screensaver/)).toBeVisible();
    await expect(page.getByLabel('Override (0-100, empty=auto)', { exact: true })).toBeVisible();
    await page.getByLabel('Content', { exact: true }).selectOption('scheduled');
    await expect(page.getByLabel('Playlist candidate', { exact: true })).toBeVisible();
    await expect(page.locator('#overlay_effect_preset_id')).toHaveAttribute('aria-label', 'Effect background');
  });

  test('pixel art pages do not overflow at 390 width', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    for (const path of ['/admin/pixelarts', '/admin/pixelarts/new']) {
      await page.goto(path);
      await page.locator('#gallery-import-btn, #media-import-btn').first().click();
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
      expect(overflow, `overflow on ${path}`).toBeLessThanOrEqual(2);
    }
  });
});

test.describe('Dynamic editor control accessibility', () => {
  test('playlist schedule window rows are labelled', async ({ page }) => {
    await page.goto('/admin/playlists/new');
    await page.click('#add-window');
    await expect(page.getByLabel('Window 1 start time', { exact: true })).toBeVisible();
    await expect(page.getByLabel('Window 1 Mon', { exact: true })).toBeVisible();
    await expect(page.getByLabel('Window 1 priority', { exact: true })).toBeVisible();
    await expectNoUnlabeledFormControls(page);

    await page.goto('/admin/playlists/1/edit');
    if (await page.getByRole('heading', { name: 'Edit Playlist' }).count()) {
      await expectNoUnlabeledFormControls(page);
    }
  });

  test('scene trigger rows are labelled', async ({ page }) => {
    await page.goto('/admin/scenes/new');
    await expect(page.getByLabel('Group 1 condition 1 entity', { exact: true })).toBeVisible();
    await expect(page.getByLabel('Group 1 condition 1 operator', { exact: true })).toBeVisible();
    await expectNoUnlabeledFormControls(page);
    await page.getByRole('button', { name: 'Add group', exact: true }).click();
    await expect(page.getByLabel('Group 2 condition 1 entity', { exact: true })).toBeVisible();
    await expectNoUnlabeledFormControls(page);

    await page.goto('/admin/scenes/1/edit');
    if (await page.getByRole('heading', { name: 'Edit Scene' }).count()) {
      await expectNoUnlabeledFormControls(page);
    }
  });

  test('event rule condition and sequence rows are labelled', async ({ page }) => {
    await page.goto('/admin/eventrules/new');
    await expect(page.getByLabel(/^Condition \d+ path$/).first()).toBeVisible();
    await expectNoUnlabeledFormControls(page);

    await page.getByRole('button', { name: /^Add condition to group / }).first().click();
    await expect(page.getByLabel(/^Condition \d+ value$/).first()).toBeVisible();
    await expectNoUnlabeledFormControls(page);

    await page.locator('#trigger_mode').selectOption('sequence');
    await page.locator('#seq-add-step').click();
    await expect(page.getByLabel('Step 3 hold value', { exact: true })).toBeVisible();
    await expectNoUnlabeledFormControls(page);
  });

  test('pixel art editors have labelled dynamic controls', async ({ page }) => {
    await page.goto('/admin/pixelarts');
    await page.click('#gallery-import-btn');
    await expectNoUnlabeledFormControls(page);

    await page.goto('/admin/pixelarts/new');
    await page.click('#add-colorslot');
    await page.click('#add-framerule');
    await page.click('#add-overlay');
    await page.click('#media-import-btn');
    await expect(page.getByLabel('Palette color 1', { exact: true })).toBeVisible();
    await expect(page.getByLabel('Frame 1 duration (ms)', { exact: true })).toBeVisible();
    await expect(page.getByLabel('Overlay 1 format', { exact: true })).toBeVisible();
    await expectNoUnlabeledFormControls(page);
  });
});
