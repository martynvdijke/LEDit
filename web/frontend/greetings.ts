async function fetchJSON(url: string, opts?: RequestInit) {
  const r = await fetch(url, { ...opts, headers: { "Content-Type": "application/json", ...(opts?.headers || {}) } });
  if (!r.ok) throw new Error((await r.text()).trim() || `Request failed (${r.status})`);
  return r.json();
}

type ToastKind = 'info' | 'success' | 'warn' | 'error';
function notify(message: string, kind: ToastKind = 'info'): void {
  const toast = (window as unknown as { leditToast?: (m: string, k?: ToastKind) => void }).leditToast;
  if (toast) toast(message, kind);
  else if (kind === 'error') alert(message);
}
async function askConfirm(message: string, actionLabel: string): Promise<boolean> {
  const confirmFn = (window as unknown as { leditConfirm?: (m: string, o?: { actionLabel?: string }) => Promise<boolean> }).leditConfirm;
  if (confirmFn) return confirmFn(message, { actionLabel });
  return confirm(message);
}

const modal = document.getElementById('greeting-modal') as HTMLElement | null;
const modalClose = document.getElementById('modal-close') as HTMLButtonElement | null;
const greetingForm = document.getElementById('greeting-form') as HTMLFormElement | null;

function showModal(edit: any = null) {
  if (!modal) return;
  modal.style.display = 'flex';
  modal.removeAttribute('aria-hidden');
  (document.getElementById('f-id') as HTMLInputElement).value = edit && edit.id ? String(edit.id) : '';
  (document.getElementById('f-name') as HTMLInputElement).value = edit ? edit.name : '';
  (document.getElementById('f-entity') as HTMLInputElement).value = edit ? edit.entity_path : '';
  (document.getElementById('f-match') as HTMLInputElement).value = edit ? edit.match_value : 'home';
  (document.getElementById('f-operator') as HTMLSelectElement).value = edit ? edit.match_operator : 'eq';
  (document.getElementById('f-template') as HTMLInputElement).value = edit ? edit.message_template : '';
  (document.getElementById('f-ttl') as HTMLInputElement).value = edit ? String(edit.ttl_seconds) : '30';
  (document.getElementById('f-cooldown') as HTMLInputElement).value = edit ? String(edit.cooldown_minutes) : '30';
  (document.getElementById('f-qs') as HTMLInputElement).value = edit ? edit.quiet_hours_start || '' : '';
  (document.getElementById('f-qe') as HTMLInputElement).value = edit ? edit.quiet_hours_end || '' : '';
  (document.getElementById('f-enabled') as HTMLInputElement).checked = edit ? edit.enabled : true;
  (document.getElementById('modal-title') as HTMLElement).textContent = edit && edit.id ? 'Edit Greeting' : 'New Greeting';
  const errorEl = document.getElementById('greeting-form-error');
  if (errorEl) { errorEl.textContent = ''; errorEl.hidden = true; }
  (document.getElementById('f-name') as HTMLInputElement).focus();
}
function hideModal() {
  if (!modal) return;
  modal.style.display = 'none';
  modal.setAttribute('aria-hidden', 'true');
}

document.getElementById('btn-add')?.addEventListener('click', () => showModal());
document.getElementById('btn-add-person')?.addEventListener('click', () => showModal({ name: 'Maria', entity_path: 'person.maria', match_value: 'home', match_operator: 'eq', message_template: 'Welcome home, {name}!', ttl_seconds: 30, cooldown_minutes: 30, enabled: true }));
document.getElementById('btn-add-room')?.addEventListener('click', () => showModal({ name: 'Meeting Room', entity_path: 'binary_sensor.room_occupied', match_value: 'on', match_operator: 'eq', message_template: 'Room busy until {until}', ttl_seconds: 60, cooldown_minutes: 5, enabled: true }));
modalClose?.addEventListener('click', hideModal);
modal?.addEventListener('click', (event) => {
  if (event.target === modal) hideModal();
});
document.addEventListener('keydown', (event) => {
  if (event.key === 'Escape' && modal && modal.style.display === 'flex') {
    hideModal();
    modalClose?.focus();
  }
});

greetingForm?.addEventListener('submit', async (e) => {
  e.preventDefault();
  const submitBtn = greetingForm.querySelector<HTMLButtonElement>('button[type="submit"]');
  const errorEl = document.getElementById('greeting-form-error');
  const id = (document.getElementById('f-id') as HTMLInputElement).value;
  const body: any = {
    name: (document.getElementById('f-name') as HTMLInputElement).value.trim(),
    entity_path: (document.getElementById('f-entity') as HTMLInputElement).value.trim(),
    match_value: (document.getElementById('f-match') as HTMLInputElement).value.trim(),
    match_operator: (document.getElementById('f-operator') as HTMLSelectElement).value,
    message_template: (document.getElementById('f-template') as HTMLInputElement).value,
    ttl_seconds: parseInt((document.getElementById('f-ttl') as HTMLInputElement).value, 10),
    cooldown_minutes: parseInt((document.getElementById('f-cooldown') as HTMLInputElement).value, 10),
    enabled: (document.getElementById('f-enabled') as HTMLInputElement).checked,
  };
  const qs = (document.getElementById('f-qs') as HTMLInputElement).value.trim();
  const qe = (document.getElementById('f-qe') as HTMLInputElement).value.trim();
  if (qs) body.quiet_hours_start = qs;
  if (qe) body.quiet_hours_end = qe;
  if (errorEl) { errorEl.textContent = ''; errorEl.hidden = true; }
  if (submitBtn) { submitBtn.disabled = true; submitBtn.setAttribute('aria-busy', 'true'); submitBtn.textContent = 'Saving…'; }
  try {
    if (id) await fetchJSON(`/admin/api/greetings/${id}`, { method: 'PUT', body: JSON.stringify(body) });
    else await fetchJSON(`/admin/api/greetings`, { method: 'POST', body: JSON.stringify(body) });
    location.reload();
  } catch (err: any) {
    const msg = err?.message || 'Could not save the greeting.';
    if (errorEl) { errorEl.textContent = msg; errorEl.hidden = false; }
    notify(msg, 'error');
    if (submitBtn) { submitBtn.disabled = false; submitBtn.removeAttribute('aria-busy'); submitBtn.textContent = 'Save'; }
  }
});

// delegate table actions
let cache: any[] = [];
async function loadCache() {
  try { cache = await fetchJSON('/admin/api/greetings'); } catch { /* fall back to row data */ }
}
void loadCache();
document.getElementById('greetings-body')?.addEventListener('click', async (e) => {
  const target = e.target as HTMLElement;
  const button = target.closest<HTMLButtonElement>('button');
  const row = target.closest<HTMLTableRowElement>('tr');
  if (!button || !row) return;
  const id = row.dataset.id;
  if (button.classList.contains('btn-delete')) {
    if (!(await askConfirm('Delete this greeting? It will stop greeting automatically.', 'Delete'))) return;
    row.setAttribute('aria-busy', 'true');
    button.disabled = true;
    try {
      const res = await fetch(`/admin/api/greetings/${id}`, { method: 'DELETE' });
      if (!res.ok) throw new Error((await res.text()).trim() || 'Delete failed');
      location.reload();
    } catch (err: any) {
      row.removeAttribute('aria-busy');
      button.disabled = false;
      notify(err?.message || 'Delete failed.', 'error');
    }
  } else if (button.classList.contains('btn-test')) {
    button.disabled = true;
    button.setAttribute('aria-busy', 'true');
    const original = button.textContent;
    button.textContent = 'Sending…';
    try {
      const res = await fetch(`/admin/api/greetings/${id}/test`, { method: 'POST' });
      if (res.ok) notify('Test sent.', 'success');
      else notify((await res.text()).trim() || 'Test failed.', 'error');
    } catch {
      notify('Test request failed.', 'error');
    } finally {
      button.disabled = false;
      button.removeAttribute('aria-busy');
      button.textContent = original || 'Test';
    }
  } else if (button.classList.contains('btn-edit')) {
    if (cache.length === 0) await loadCache();
    const found = cache.find((x) => String(x.id) === id);
    showModal(found || { id, name: row.children[0].textContent });
  }
});
