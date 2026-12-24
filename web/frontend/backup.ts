const includeSecrets = document.getElementById('include-secrets') as HTMLInputElement;
const includeMedia = document.getElementById('include-media') as HTMLInputElement;
const secretsWarning = document.getElementById('secrets-warning') as HTMLElement;
const downloadBtn = document.getElementById('download-btn') as HTMLButtonElement;
const fileInput = document.getElementById('backup-file') as HTMLInputElement;
const previewBtn = document.getElementById('preview-btn') as HTMLButtonElement;
const confirmBtn = document.getElementById('confirm-btn') as HTMLButtonElement;
const diffTable = document.getElementById('diff-table') as HTMLElement;
const importResult = document.getElementById('import-result') as HTMLElement;
const backupStatus = document.getElementById('backup-status') as HTMLElement | null;

function notify(message: string, kind: 'info' | 'success' | 'warn' | 'error' = 'info'): void {
  const toast = (window as unknown as { leditToast?: (m: string, k?: string) => void }).leditToast;
  if (toast) toast(message, kind);
  if (backupStatus) backupStatus.textContent = message;
}

includeSecrets?.addEventListener('change', () => { secretsWarning.style.display = includeSecrets.checked ? 'block' : 'none'; });
downloadBtn?.addEventListener('click', async () => {
  const params = new URLSearchParams();
  if (includeSecrets.checked) params.set('include_secrets', 'true');
  if (includeMedia.checked) params.set('include_media', 'true');
  const original = downloadBtn.textContent;
  downloadBtn.disabled = true;
  downloadBtn.setAttribute('aria-busy', 'true');
  downloadBtn.textContent = 'Preparing…';
  try {
    const res = await fetch(`/admin/api/backup/export?${params.toString()}`, { credentials: 'same-origin' });
    if (!res.ok) throw new Error((await res.text()).trim() || `Export failed (HTTP ${res.status})`);
    const blob = await res.blob();
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    const cd = res.headers.get('Content-Disposition') || '';
    const m = cd.match(/filename="?([^"]+)"?/);
    a.download = m ? m[1] : 'backup.json';
    a.href = url;
    a.click();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
    notify('Backup download started.', 'success');
  } catch (err) {
    const message = err instanceof Error ? err.message : 'Export failed.';
    notify(message || 'Export failed.', 'error');
    if (importResult) importResult.textContent = message;
  } finally {
    downloadBtn.disabled = false;
    downloadBtn.removeAttribute('aria-busy');
    downloadBtn.textContent = original || 'Download backup';
  }
});

async function doImport(dryRun: boolean): Promise<void> {
  const file = fileInput.files?.[0];
  if (!file) {
    notify('Choose a backup file first.', 'warn');
    fileInput.focus();
    return;
  }
  const activeBtn = dryRun ? previewBtn : confirmBtn;
  const original = activeBtn.textContent;
  previewBtn.disabled = true;
  confirmBtn.disabled = true;
  activeBtn.setAttribute('aria-busy', 'true');
  activeBtn.textContent = dryRun ? 'Checking…' : 'Importing…';
  if (importResult) {
    importResult.className = 'mt-2 small text-muted';
    importResult.textContent = dryRun ? 'Validating backup…' : 'Importing backup…';
  }
  try {
    const fd = new FormData();
    fd.append('file', file);
    const buf = await file.arrayBuffer();
    const isZip = file.name.endsWith('.zip');
    const params = new URLSearchParams();
    if (dryRun) params.set('dry_run', 'true');
    const res = await fetch(`/admin/api/backup/import?${params.toString()}`, {
      method: 'POST',
      body: isZip ? buf : new Blob([buf], { type: 'application/json' }),
      credentials: 'same-origin',
      headers: isZip ? { 'Content-Type': 'application/zip' } : { 'Content-Type': 'application/json' },
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || data.message || `Request failed (HTTP ${res.status})`);
    if (dryRun) {
      renderDiff(data);
      confirmBtn.disabled = false;
      if (importResult) {
        importResult.className = 'mt-2 small text-muted';
        importResult.textContent = 'Dry run complete — review the diff, then confirm the import.';
      }
      notify('Dry run complete. Review the diff before importing.', 'success');
    } else {
      if (importResult) {
        importResult.className = 'mt-2 small text-success';
        importResult.textContent = 'Import completed.';
      }
      notify('Backup imported.', 'success');
    }
  } catch (err) {
    const message = err instanceof Error ? err.message : 'Import failed.';
    if (importResult) {
      importResult.className = 'mt-2 small text-danger';
      importResult.textContent = message;
    }
    notify(message || 'Import failed.', 'error');
  } finally {
    activeBtn.removeAttribute('aria-busy');
    activeBtn.textContent = original || (dryRun ? 'Preview (dry-run)' : 'Confirm import');
    previewBtn.disabled = false;
    if (dryRun) confirmBtn.disabled = true;
  }
}

function renderDiff(data: any): void {
  const diff = data.diff || data;
  let html = '<div class="table-responsive"><table class="table table-sm mb-0"><thead><tr><th>type</th><th>create</th><th>update</th><th>skip</th><th>conflict</th></tr></thead><tbody>';
  const perType = diff.per_type || diff.PerType || {};
  let any = false;
  for (const [k, v] of Object.entries(perType as any)) {
    any = true;
    html += `<tr><td>${k}</td><td>${(v as any).create}</td><td>${(v as any).update}</td><td>${(v as any).skip}</td><td>${(v as any).conflict}</td></tr>`;
  }
  if (!any) html += '<tr><td colspan="5" class="text-muted">No changes detected.</td></tr>';
  html += '</tbody></table></div>';
  if (diff.dangling_refs?.length) html += `<p class="small text-warning mt-2 mb-0">Dangling references: ${diff.dangling_refs.join(', ')}</p>`;
  diffTable.innerHTML = html;
}
previewBtn?.addEventListener('click', () => { void doImport(true); });
confirmBtn?.addEventListener('click', () => { void doImport(false); });
