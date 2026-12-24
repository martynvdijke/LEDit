async function loadWeights(): Promise<void> {
  const el = document.getElementById('weights-body');
  const sub = document.getElementById('weights-subtitle');
  const notice = document.getElementById('collecting-notice');
  if (!el) return;

  const esc = (value: unknown): string => {
    const div = document.createElement('div');
    div.textContent = value == null ? '' : String(value);
    return div.innerHTML;
  };
  const loadingRow = (label: string): string =>
    `<tr><td colspan="6" class="text-muted"><span class="spinner-border spinner-border-sm me-2" aria-hidden="true"></span>${esc(label)}</td></tr>`;

  el.innerHTML = loadingRow('Loading weights…');
  try {
    const r = await fetch('/api/analytics/weights', { credentials: 'same-origin' });
    if (r.status === 401 || r.status === 403) {
      el.innerHTML = '<tr><td colspan="6" class="text-muted">Sign in as an administrator to view rotation weights.</td></tr>';
      if (sub) sub.textContent = '';
      return;
    }
    if (!r.ok) throw new Error(`HTTP ${r.status}`);
    const j = await r.json();
    const w = j.weights || {};
    const d = j.displays || {};
    const s = j.skips || {};
    const cfg = j.config || { window_days: 14, half_life_days: 7, floor: 0.05, epsilon: 0.15 };
    if (sub) sub.textContent = `Window ${cfg.window_days}d · half-life ${cfg.half_life_days}d · floor ${Math.round(cfg.floor * 100)}% · ε ${cfg.epsilon} · updated just now`;
    if (notice) (notice as HTMLElement).style.display = j.collectingData ? 'block' : 'none';
    const rows = Object.keys(w).map((k) => {
      const disp = d[k] || 0;
      const sk = s[k] || 0;
      const rate = disp ? (sk / disp).toFixed(2) : '0.00';
      const weight = Number(w[k] as number);
      const pct = Math.max(0, Math.min(100, Math.round(weight * 100)));
      const bar = `<div class="weight-bar" title="weight ${weight.toFixed(3)}"><span style="width:${pct}%"></span></div>`;
      return `<tr><td>${esc(k)}</td><td>${disp}</td><td>${sk}</td><td>${rate}</td><td>${weight.toFixed(3)}</td><td style="width:130px">${bar}</td></tr>`;
    }).join('');
    el.innerHTML = rows || '<tr><td colspan="6" class="text-muted">No source weights yet — weights appear after displays are recorded.</td></tr>';
  } catch {
    el.innerHTML = '<tr><td colspan="6" class="text-danger" role="alert">Could not load rotation weights. Refresh to try again.</td></tr>';
    if (sub) sub.textContent = 'Weight data unavailable right now.';
  }
}
void loadWeights();
