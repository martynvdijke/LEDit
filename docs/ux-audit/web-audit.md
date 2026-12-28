# LEDit Web UI/UX Audit (v1.66.4)

Date: 2026-12-28
Scope: public pages, every admin section, all 36 datasource forms, key edit/create forms and the mobile drawer at 390×844. Tested against a freshly built local server seeded with representative devices, playlists, scenes, schedules, groups, alarm, event rule, greeting, input bindings, composition, matrix layout and datasources.

## Evidence

- Full desktop screenshots (1440×900, full page): `docs/ux-audit/screenshots/web/desktop/` (110 pages)
- Mobile screenshots (390×844): `docs/ux-audit/screenshots/web/mobile/`
- Automated checks (horizontal overflow, JS errors, unlabelled buttons, broken images): `docs/ux-audit/web-issues.json`
- Accessibility label-target scan: `/tmp/opencode/a11y.json`

## Overall impression

The dark "control room" visual system is cohesive and clearly branded. Navigation, page headers, cards, buttons, forms and tables are consistent. Sidebar filtering, the mobile drawer, inline previews, and the dense datasource add menu all work. No broken layouts or visual regressions were found on the main pages or on the 36 datasource creation forms.

## Issues found

### P0 — broken features

1. **Effect editor crashes on `/admin/effects/new` and edit**
   - `pageerror: r.map is not a function`; the preview and editor controls do not initialise.
   - Cause: `handlers/effects.go` passes `editorJSON` as a plain Go `string`; `effect_form.html` emits it inside `<script>`, so html/template produces a quoted JS string. `effect_editor.ts` then calls `.map` on it.
   - Fix: return/emit `template.JS` for the descriptor array and add a regression test (Go handler test + Playwright coverage for the effect editor).

### P1 — layout / responsive / accessibility

2. **MQTT and Telegram pages overflow horizontally on desktop and mobile**
   - Measured document width 2069px (MQTT) and 2216px (Telegram) at a 1440px viewport.
   - Cause: `.alert` is a non-wrapping flex container; the long info boxes in `mqtt.html` and `telegram.html` contain raw `<strong>`/`<code>`/text children, so every inline element becomes a separate flex item.
   - Fix: wrap alert copy in a single `<span>` in the two templates, and harden `.alert` (`flex-wrap: wrap`, min-width 0 on children, `overflow-wrap: anywhere` for code).
   - Apply the same wrapper/overflow hardening to the catalog hint alerts (`plugin_catalog.html`, `artifact_catalog.html`) and audit other raw-content alerts.

3. **Pixel-art import modal can overflow narrow phones**
   - Inline card style uses `min-width: 380px; max-width: 90vw`; on 360–390px screens the minimum width exceeds the available viewport.
   - Fix: responsive `width: min(480px, calc(100vw - 32px)); min-width: 0; max-width: calc(100vw - 32px)` on both pixel-art pages and accessible names on the palette inputs.

4. **Unassociated form controls in several editors**
   - Device new/edit: `playlist_id`, `candidate-picker`, `brightness_override` (and sensor config label) have no accessible name.
   - Playlist edit adds 5 unlabelled dynamic item inputs.
   - Scene new/edit: 4 dynamic trigger inputs.
   - Event rule new: 16 condition/action row controls.
   - Pixel-art editor: palette and import inputs.
   - Fix the static device labels first with `for`/`aria-label`; add aria-labels to high-traffic dynamic row fields where the row already renders a visible label/heading.

### P2 — polish / consistency

5. **Sparse datasource forms**: most datasource create screens contain only a name + URL/token field with no description of what the datasource shows or where to find the token. Consider a short helper line per source in a follow-up; out of scope for the bounded fixes here.
6. **Alert consistency**: many templates still use bare `<div class="alert ...">{{.error}}</div>` instead of the `<span>` pattern used by login/setup. The span wrapper is harmless and improves wrap/accessibility; normalise high-traffic templates while touching alert CSS.
7. **Mobile screenshot set** should use only valid routes; note that `/admin/playlist/:id/edit` and `/admin/device-preview` are not real routes (correct: `/admin/playlists/:id/edit` and `/admin/devices/:id/preview`).

## Suggested regression coverage

- Go test asserting the effect create/edit page contains `window.EFFECT_DESCRIPTORS = [` (unquoted array).
- Playwright test for `/admin/effects/new` (no page errors, editor initialises) and a mobile-width check for `/admin/mqtt`, `/admin/telegram`, `/admin/plugins/catalog`, `/admin/artifacts/catalog` with no horizontal overflow.
- Keep the broader Playwright chromium suite green.
