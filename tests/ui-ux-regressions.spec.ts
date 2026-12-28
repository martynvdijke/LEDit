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

  test('datasource menu filters, groups and cooperates with nav filter', async ({ page }) => {
    await page.goto('/admin/');
    await page.locator('details.nav-datasources > summary').click();

    const filter = page.getByLabel('Filter datasources', { exact: true });
    await expect(filter).toBeVisible();
    await expect(filter).toHaveAttribute('placeholder', 'Filter datasources');

    // All links preserved and grouped into clear categories.
    await expect(page.locator('.nav-submenu a')).toHaveCount(40);
    await expect(page.locator('.nav-submenu-label')).toHaveText([
      'Media & Photos',
      'Home & Automation',
      'News & Info',
      'Utilities',
      'Custom & Content',
    ]);
    await expect(page.locator('.nav-submenu-group')).toHaveCount(5);

    await filter.fill('radarr');
    await expect(page.locator('.nav-submenu a:visible')).toHaveCount(1);
    await expect(page.locator('.nav-submenu a:visible')).toHaveText('Radarr');
    await expect(page.locator('[data-datasource-empty]')).toBeHidden();

    await filter.fill('zzzz-no-match');
    await expect(page.locator('.nav-submenu a:visible')).toHaveCount(0);
    await expect(page.locator('[data-datasource-empty]')).toBeVisible();
    await expect(page.locator('[data-datasource-empty]')).toHaveText('No matching datasources');
    await expect(page.locator('.nav-submenu-group:visible')).toHaveCount(0);

    // Escape clears the datasource filter and restores all links.
    await filter.press('Escape');
    await expect(filter).toHaveValue('');
    await expect(page.locator('.nav-submenu a:visible')).toHaveCount(40);
    await expect(page.locator('[data-datasource-empty]')).toBeHidden();

    // Existing global nav filter still works and combines with the submenu filter.
    await filter.fill('sonarr');
    await expect(page.locator('.nav-submenu a:visible')).toHaveText('Sonarr');
    const navFilter = page.locator('[data-nav-filter]');
    await navFilter.fill('sonarr');
    await expect(page.locator('details.nav-datasources')).toBeVisible();
    await expect(page.locator('.nav-submenu a:visible')).toHaveText('Sonarr');

    await navFilter.fill('devices');
    await expect(page.locator('#primary-nav a.nav-link', { hasText: 'Devices' })).toBeVisible();
    await expect(page.locator('details.nav-datasources')).toBeHidden();
    await navFilter.fill('');
    await expect(page.locator('details.nav-datasources')).toBeVisible();
    await filter.press('Escape');
    await expect(page.locator('.nav-submenu a:visible')).toHaveCount(40);
  });

  test('every datasource create page renders purpose/help copy', async ({ page, request }) => {
    await page.goto('/admin/');
    const links = await page.evaluate(() => {
      return [...document.querySelectorAll('.nav-submenu a')].map((a) => ({
        href: a.getAttribute('href') || '',
        name: (a.textContent || '').trim(),
      }));
    });
    expect(links.length).toBeGreaterThanOrEqual(40);

    for (const link of links) {
      const res = await request.get(link.href);
      expect(res.status(), `${link.name} ${link.href}`).toBe(200);
      const html = await res.text();
      const match = html.match(/<p[^>]*data-datasource-help[^>]*>([\s\S]*?)<\/p>/);
      expect(match, `help line for ${link.href}`).not.toBeNull();
      const text = (match![1] || '').replace(/<[^>]+>/g, '').trim();
      expect(text.length, `help text for ${link.href}`).toBeGreaterThan(10);
    }

    // Representative visual check that the copy renders near the form heading.
    await page.goto('/admin/datasources/weather/new');
    await expect(page.locator('[data-datasource-help]')).toBeVisible();
    await expect(page.locator('[data-datasource-help]')).toContainText('weather');
  });

  test('alert bodies use a single span wrapper for consistent wrapping', async ({ page }) => {
    for (const path of ['/admin/mqtt', '/admin/telegram', '/admin/webhook']) {
      await page.goto(path);
      const badAlerts = await page.evaluate(() => {
        return [...document.querySelectorAll('.alert')].map((el) => {
          const directText = [...el.childNodes]
            .filter((n) => n.nodeType === Node.TEXT_NODE)
            .map((n) => n.textContent || '')
            .join('')
            .trim();
          const first = el.firstElementChild;
          return {
            directText,
            firstTag: first ? first.tagName : '',
            text: (el.textContent || '').trim().slice(0, 40),
          };
        }).filter((a) => a.directText !== '' || (a.firstTag && a.firstTag !== 'SPAN' && a.firstTag !== 'FORM'));
      });
      expect(badAlerts, `alert markup on ${path}`).toEqual([]);
    }
  });

  test('compact touch targets meet minimum size without mobile overflow', async ({ page, request }) => {
    await page.setViewportSize({ width: 390, height: 844 });

    const check = async (path: string, before?: () => Promise<void>) => {
      await page.goto(path);
      if (before) await before();
      const small = await page.evaluate(() => {
        const root = document.querySelector('main, .container-fluid') || document.body;
        const selector = 'a[href], button, input:not([type=hidden]), select, textarea, summary, [role="button"]';
        return [...root.querySelectorAll(selector)]
          .filter((el) => {
            const r = el.getBoundingClientRect();
            if (r.width < 1 || r.height < 1) return false;
            const cs = getComputedStyle(el);
            if (cs.visibility === 'hidden' || cs.display === 'none') return false;
            if (el.closest('[hidden]') || el.classList.contains('sr-only')) return false;
            return r.width < 23.5 || r.height < 23.5;
          })
          .map((el) => ({
            tag: el.tagName,
            id: el.id,
            cls: typeof el.className === 'string' ? el.className : '',
            text: (el.textContent || '').trim().slice(0, 24),
            w: Math.round(el.getBoundingClientRect().width * 10) / 10,
            h: Math.round(el.getBoundingClientRect().height * 10) / 10,
          }));
      });
      expect(small, `small targets on ${path}`).toEqual([]);
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
      expect(overflow, `horizontal overflow on ${path}`).toBeLessThanOrEqual(2);
    };

    await check('/admin/settings');
    await check('/admin/devices');
    await check('/admin/devices/new');
    await check('/admin/alarms/new');
    await check('/admin/guest-remotes');

    // Create a playlist with a schedule window so edit renders its dense rows.
    const name = `PW-touch-${Date.now()}`;
    const createRes = await request.post('/admin/playlists/new', {
      form: {
        name,
        enabled: 'on',
        items: '[]',
        schedule_windows: JSON.stringify([{ days: [1, 2, 3, 4, 5], start: '07:00', end: '09:00' }]),
      },
      maxRedirects: 0,
    });
    expect([200, 302]).toContain(createRes.status());
    await page.goto('/admin/playlists');
    const editHref = await page
      .locator('#playlists-table tr', { hasText: name })
      .locator('a', { hasText: 'Edit' })
      .getAttribute('href');
    expect(editHref, 'playlist edit link').toMatch(/^\/admin\/playlists\/\d+\/edit$/);
    const playlistId = editHref!.match(/\/admin\/playlists\/(\d+)\/edit/)![1];
    try {
      await check(`/admin/playlists/${playlistId}/edit`, async () => {
        await expect(page.locator('#windows-list .list-group-item')).toBeVisible();
      });
    } finally {
      await request.post(`/admin/playlists/${playlistId}/delete`).catch(() => {});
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
