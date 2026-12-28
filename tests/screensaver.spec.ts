import { test, expect } from './fixtures';

function pwName(p: string) { return `PW-${test.info().parallelIndex}-${Math.random().toString(36).slice(2, 6)}-${p}`; }

test.describe('Screensaver E2E', () => {
  test('playlist with screensaver:starfield + weather animates over WS', async ({ page, request, wsFeed }) => {
    let playlistId = '';
    let deviceId = '';
    let weatherId = 1;
    try {
      const wRes = await request.post('/admin/datasources/weather/new', {
        form: { token: 'tok', url: 'http://example.com/weather' },
      });
      expect([200, 302].includes(wRes.status())).toBeTruthy();
      for (let i = 1; i < 20; i++) {
        const pr = await request.get(`/admin/preview?type=weather&id=${i}&w=64&h=64`);
        if (pr.status() === 200) { weatherId = i; break; }
      }

      const plName = pwName('ScreenPl');
      await page.goto('/admin/playlists/new');
      await page.fill('#name', plName);
      // Set items directly via JS (screensaver:0 + weather)
      const items = JSON.stringify([
        { source_type: 'screensaver', source_id: 0 },
        { source_type: 'weather', source_id: weatherId },
      ]);
      await page.evaluate((v) => {
        const el = document.getElementById('items') as HTMLInputElement;
        if (el) el.value = v;
      }, items);
      await page.click('button[type="submit"]');
      await expect(page).toHaveURL(/\/admin\/playlists/);

      const plList = await (await request.get('/admin/playlists')).text();
      const all = [...plList.matchAll(/\/admin\/playlists\/(\d+)\/edit/g)].map(x => x[1]);
      playlistId = all[all.length - 1] || '';
      expect(playlistId).not.toBe('');

      const devName = pwName('ScreenDev');
      const devRes = await request.post('/admin/devices/new', {
        form: {
          name: devName,
          ip: '127.0.0.1',
          port: '6270',
          width: '64',
          height: '64',
          refresh_interval: '1',
          enabled: 'on',
          content_mode: 'playlist',
          playlist_id: playlistId,
        },
      });
      expect([200, 302].includes(devRes.status())).toBeTruthy();

      const devHtml = await (await request.get('/admin/devices')).text();
      const idx = devHtml.indexOf(devName);
      const snippet = devHtml.slice(Math.max(0, idx - 1200), idx + 1200);
      const dm = snippet.match(/\/admin\/devices\/(\d+)\/preview/) || snippet.match(/\/admin\/devices\/(\d+)\/delete/);
      deviceId = dm ? dm[1] : '';
      expect(deviceId).not.toBe('');

      await page.goto('/');
      const feed = await wsFeed(`/ws/device/${deviceId}/preview`);

      // The screensaver animates frame-by-frame; frames stream at roughly one
      // per refresh interval. Collect frames until we have seen at least two
      // distinct images, bounded by an overall deadline so a stuck stream fails
      // with useful diagnostics rather than a single short timeout.
      const deadline = Date.now() + 20000;
      const images: string[] = [];
      const formats: string[] = [];
      let frameCount = 0;
      let lastError = '';
      while (Date.now() < deadline) {
        const remaining = Math.max(1, deadline - Date.now());
        try {
          const f = await feed.nextFrame(Math.min(remaining, 5000));
          frameCount++;
          if (f.format) formats.push(f.format);
          if (typeof f.image === 'string' && f.image.length > 0) {
            images.push(f.image);
            if (new Set(images).size >= 2) break;
          }
        } catch (e) {
          lastError = e instanceof Error ? e.message : String(e);
        }
      }
      expect(frameCount, `expected PNG frames, saw ${frameCount} (formats: ${formats.join(', ') || 'none'})`).toBeGreaterThan(0);
      expect(formats.every((f) => f === 'PNG'), `expected all frames to be PNG, got: ${formats.join(', ')}`).toBeTruthy();
      const distinct = new Set(images).size;
      expect(
        distinct,
        `expected >=2 distinct frame images to prove animation, got ${distinct} from ${images.length} image frames (${frameCount} total frames)${lastError ? `; last error: ${lastError}` : ''}`,
      ).toBeGreaterThanOrEqual(2);
    } finally {
      if (deviceId) await request.post(`/admin/devices/${deviceId}/delete`).catch(() => {});
      if (playlistId) await request.post(`/admin/playlists/${playlistId}/delete`).catch(() => {});
      for (let i = 1; i < 20; i++) await request.post(`/admin/datasources/weather/${i}/delete`).catch(() => {});
    }
  });
});
