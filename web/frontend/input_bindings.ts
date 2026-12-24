async function fetchJSON(url: string, opts: RequestInit = {}): Promise<any> {
  const r = await fetch(url, {
    ...opts,
    headers: { "Content-Type": "application/json", ...(opts.headers || {}) },
  });
  if (!r.ok) throw new Error((await r.text()).trim() || `Request failed (${r.status})`);
  return r.json();
}

function notify(message: string, kind: 'info' | 'success' | 'warn' | 'error' = 'info'): void {
  const toast = (window as unknown as { leditToast?: (m: string, k?: string) => void }).leditToast;
  if (toast) toast(message, kind);
}

const bindingModal = document.getElementById('binding-modal') as HTMLElement | null;
const bindingClose = document.getElementById('modal-close') as HTMLButtonElement | null;

function showModal(edit: any = null): void {
  const modal = document.getElementById('binding-modal') as HTMLElement;
  modal.style.display = 'flex';
  modal.removeAttribute('aria-hidden');
  (document.getElementById('modal-title') as HTMLElement).textContent = edit && edit.id ? 'Edit Input Binding' : 'New Input Binding';
  (document.getElementById('f-id') as HTMLInputElement).value = edit?.id ? String(edit.id) : '';
  (document.getElementById('f-device') as HTMLInputElement).value = edit?.device_id ? String(edit.device_id) : '';
  (document.getElementById('f-source') as HTMLSelectElement).value = edit?.source || '';
  (document.getElementById('f-event') as HTMLSelectElement).value = edit?.event || '';
  (document.getElementById('f-match') as HTMLInputElement).value = edit?.match || '';
  (document.getElementById('f-action') as HTMLTextAreaElement).value = edit?.action || '';
  (document.getElementById('f-order') as HTMLInputElement).value =
    edit?.order !== undefined && edit?.order !== null ? String(edit.order) : '0';
  (document.getElementById('f-enabled') as HTMLInputElement).checked = edit ? !!edit.enabled : true;
  const errorEl = document.getElementById('binding-form-error');
  if (errorEl) { errorEl.textContent = ''; errorEl.hidden = true; }
  (document.getElementById('f-device') as HTMLInputElement).focus();
}

function hideModal(): void {
  if (!bindingModal) return;
  bindingModal.style.display = 'none';
  bindingModal.setAttribute('aria-hidden', 'true');
}

bindingModal?.addEventListener('click', (event) => {
  if (event.target === bindingModal) hideModal();
});
document.addEventListener('keydown', (event) => {
  if (event.key === 'Escape' && bindingModal && bindingModal.style.display === 'flex') {
    hideModal();
    bindingClose?.focus();
  }
});

document.addEventListener('DOMContentLoaded', () => {
  document.getElementById('btn-add')?.addEventListener('click', () => showModal());
  document.getElementById('modal-close')?.addEventListener('click', hideModal);

  const form = document.getElementById('binding-form') as HTMLFormElement;
  const submitBtn = form.querySelector<HTMLButtonElement>('button[type="submit"]');
  form.addEventListener('submit', async (ev) => {
    ev.preventDefault();
    const errorEl = document.getElementById('binding-form-error');
    if (errorEl) { errorEl.textContent = ''; errorEl.hidden = true; }
    const id = (document.getElementById('f-id') as HTMLInputElement).value;
    const deviceRaw = (document.getElementById('f-device') as HTMLInputElement).value.trim();
    const body = {
      device_id: deviceRaw === '' ? null : parseInt(deviceRaw, 10),
      source: (document.getElementById('f-source') as HTMLSelectElement).value,
      event: (document.getElementById('f-event') as HTMLSelectElement).value,
      match: (document.getElementById('f-match') as HTMLInputElement).value.trim(),
      action: (document.getElementById('f-action') as HTMLTextAreaElement).value.trim(),
      order: parseInt((document.getElementById('f-order') as HTMLInputElement).value, 10) || 0,
      enabled: (document.getElementById('f-enabled') as HTMLInputElement).checked,
    };
    if (submitBtn) {
      submitBtn.disabled = true;
      submitBtn.setAttribute('aria-busy', 'true');
      submitBtn.textContent = 'Saving…';
    }
    try {
      if (id) {
        await fetchJSON(`/admin/api/input-bindings/${id}`, { method: 'PUT', body: JSON.stringify(body) });
      } else {
        await fetchJSON('/admin/api/input-bindings', { method: 'POST', body: JSON.stringify(body) });
      }
      location.reload();
    } catch (err) {
      const message = (err as Error).message || 'Could not save binding.';
      if (errorEl) { errorEl.textContent = message; errorEl.hidden = false; }
      // Existing tests expect a native dialog carrying the server validation message.
      alert(message);
      if (submitBtn) {
        submitBtn.disabled = false;
        submitBtn.removeAttribute('aria-busy');
        submitBtn.textContent = 'Save';
      }
    }
  });

  let cache: any[] = [];
  async function loadCache(): Promise<void> {
    try {
      cache = await fetchJSON('/admin/api/input-bindings');
    } catch {
      cache = [];
    }
  }
  void loadCache();

  document.getElementById('input-bindings-body')?.addEventListener('click', async (ev) => {
    const target = ev.target as HTMLElement;
    const button = target.closest<HTMLButtonElement>('button');
    const row = target.closest('tr') as HTMLTableRowElement | null;
    if (!row || !button) return;
    const id = Number(row.dataset.id);
    if (button.classList.contains('btn-delete')) {
      if (!confirm('Delete this binding?')) return;
      row.setAttribute('aria-busy', 'true');
      button.disabled = true;
      try {
        await fetchJSON(`/admin/api/input-bindings/${id}`, { method: 'DELETE' });
        location.reload();
      } catch (err) {
        row.removeAttribute('aria-busy');
        button.disabled = false;
        notify((err as Error).message || 'Delete failed.', 'error');
      }
    } else if (button.classList.contains('btn-toggle')) {
      button.disabled = true;
      button.setAttribute('aria-busy', 'true');
      try {
        await fetchJSON(`/admin/api/input-bindings/${id}/toggle`, { method: 'POST' });
        location.reload();
      } catch (err) {
        button.disabled = false;
        button.removeAttribute('aria-busy');
        notify((err as Error).message || 'Toggle failed.', 'error');
      }
    } else if (button.classList.contains('btn-edit')) {
      if (!cache.length) await loadCache();
      const found = cache.find((b) => String(b.id) === String(id));
      showModal(found || { id });
    }
  });
});
