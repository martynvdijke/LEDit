import './styles.css';

// Fall back to <body> when the page has no app shell (standalone admin
// layouts) so the nav-open class still lands on an ancestor of the sidebar.
const shell = document.querySelector<HTMLElement>('[data-app-shell]') ?? document.body;
const toggle = document.querySelector<HTMLButtonElement>('[data-nav-toggle]');
const nav = document.querySelector<HTMLElement>('[data-nav]');

// ---------------------------------------------------------------------------
// Toast feedback (shared helper; also exposed for other frontend modules)
// ---------------------------------------------------------------------------

type ToastKind = 'info' | 'success' | 'warn' | 'error';

function toastStack(): HTMLElement {
  let stack = document.querySelector<HTMLElement>('.toast-stack');
  if (!stack) {
    stack = document.createElement('div');
    stack.className = 'toast-stack';
    stack.setAttribute('aria-live', 'polite');
    document.body.appendChild(stack);
  }
  return stack;
}

function showToast(message: string, kind: ToastKind = 'info', timeout = 4800): void {
  if (!message) return;
  const toast = document.createElement('div');
  toast.className = 'toast';
  toast.dataset.kind = kind;
  toast.setAttribute('role', kind === 'error' ? 'alert' : 'status');
  const text = document.createElement('span');
  text.textContent = message;
  const close = document.createElement('button');
  close.type = 'button';
  close.setAttribute('aria-label', 'Dismiss notification');
  close.textContent = '×';
  close.addEventListener('click', () => toast.remove());
  toast.appendChild(text);
  toast.appendChild(close);
  toastStack().appendChild(toast);
  if (timeout > 0) {
    window.setTimeout(() => {
      toast.style.opacity = '0';
      window.setTimeout(() => toast.remove(), 200);
    }, timeout);
  }
}

declare global {
  interface Window {
    leditToast?: (message: string, kind?: ToastKind, timeout?: number) => void;
  }
}
window.leditToast = showToast;

function setNavOpen(open: boolean): void {
  shell?.classList.toggle('nav-open', open);
  toggle?.setAttribute('aria-expanded', String(open));
  toggle?.querySelector<HTMLElement>('[aria-hidden="true"]')?.replaceChildren(open ? '✕' : '☰');
  if (open) {
    nav?.removeAttribute('aria-hidden');
  } else {
    nav?.setAttribute('aria-hidden', 'true');
  }
}

toggle?.addEventListener('click', () => {
  setNavOpen(!shell?.classList.contains('nav-open'));
});

// Escape or tapping the scrim closes the mobile drawer.
document.addEventListener('keydown', (event) => {
  if (event.key === 'Escape' && shell?.classList.contains('nav-open')) {
    setNavOpen(false);
    toggle?.focus();
  }
});
document.addEventListener('click', (event) => {
  if (!shell?.classList.contains('nav-open')) return;
  const target = event.target as HTMLElement | null;
  if (!target) return;
  if (target.closest('[data-nav]') || target.closest('[data-nav-toggle]')) return;
  setNavOpen(false);
});
window.addEventListener('resize', () => {
  if (window.innerWidth > 900 && shell?.classList.contains('nav-open')) setNavOpen(false);
});
const desktopNavMq = window.matchMedia('(min-width: 901px)');
const syncNavAriaForViewport = (): void => {
  if (desktopNavMq.matches) nav?.removeAttribute('aria-hidden');
};
desktopNavMq.addEventListener('change', syncNavAriaForViewport);
syncNavAriaForViewport();

// Sidebar semantics: current page + decorative icons.
document.querySelectorAll<HTMLElement>('.nav-link.active').forEach((link) => {
  link.setAttribute('aria-current', 'page');
});
document.querySelectorAll<HTMLElement>('.nav-icon').forEach((icon) => {
  icon.setAttribute('aria-hidden', 'true');
});

document.querySelectorAll<HTMLElement>('[data-dismiss]').forEach((element) => {
  element.addEventListener('click', () => element.closest('[role="alert"]')?.remove());
});

// ---------------------------------------------------------------------------
// Destructive actions: styled confirmation dialog for forms with data-confirm
// ---------------------------------------------------------------------------

type ConfirmOptions = { actionLabel?: string };

let confirmDialog: HTMLDialogElement | null = null;
let confirmResolve: ((confirmed: boolean) => void) | null = null;
let confirmingForm: HTMLFormElement | null = null;

function getConfirmDialog(): HTMLDialogElement {
  if (confirmDialog) return confirmDialog;
  const dialog = document.createElement('dialog');
  dialog.className = 'confirm-dialog';
  dialog.setAttribute('aria-labelledby', 'confirm-dialog-title');

  const card = document.createElement('form');
  card.method = 'dialog';
  card.className = 'confirm-dialog-card';

  const icon = document.createElement('div');
  icon.className = 'confirm-dialog-icon';
  icon.setAttribute('aria-hidden', 'true');
  icon.textContent = '!';

  const body = document.createElement('div');
  body.className = 'confirm-dialog-body';
  const title = document.createElement('h2');
  title.id = 'confirm-dialog-title';
  title.textContent = 'Confirm action';
  const message = document.createElement('p');
  message.className = 'confirm-dialog-message';
  message.dataset.confirmMessage = '';
  body.appendChild(title);
  body.appendChild(message);

  const actions = document.createElement('div');
  actions.className = 'confirm-dialog-actions';
  const cancel = document.createElement('button');
  cancel.type = 'button';
  cancel.className = 'btn btn-ghost';
  cancel.dataset.confirmCancel = '';
  cancel.textContent = 'Cancel';
  const accept = document.createElement('button');
  accept.type = 'button';
  accept.className = 'btn btn-danger';
  accept.dataset.confirmAccept = '';
  accept.textContent = 'Confirm';
  actions.appendChild(cancel);
  actions.appendChild(accept);

  card.appendChild(icon);
  card.appendChild(body);
  card.appendChild(actions);
  dialog.appendChild(card);
  document.body.appendChild(dialog);

  cancel.addEventListener('click', () => finishConfirm(false));
  accept.addEventListener('click', () => finishConfirm(true));
  dialog.addEventListener('cancel', (event) => {
    event.preventDefault();
    finishConfirm(false);
  });
  confirmDialog = dialog;
  return dialog;
}

function finishConfirm(confirmed: boolean): void {
  const resolve = confirmResolve;
  confirmResolve = null;
  if (confirmDialog?.open) {
    confirmDialog.close(confirmed ? 'accept' : 'cancel');
  } else {
    confirmDialog?.removeAttribute('open');
  }
  resolve?.(confirmed);
}

function confirmAction(message: string, options: ConfirmOptions = {}): Promise<boolean> {
  const dialog = getConfirmDialog();
  if (confirmResolve) {
    const previous = confirmResolve;
    confirmResolve = null;
    previous(false);
  }
  if (dialog.open) dialog.close('cancel');
  else dialog.removeAttribute('open');
  const messageEl = dialog.querySelector<HTMLElement>('[data-confirm-message]');
  if (messageEl) messageEl.textContent = message;
  const accept = dialog.querySelector<HTMLButtonElement>('[data-confirm-accept]');
  if (accept) accept.textContent = options.actionLabel ?? 'Confirm';
  const cancel = dialog.querySelector<HTMLButtonElement>('[data-confirm-cancel]');

  const promise = new Promise<boolean>((resolve) => {
    confirmResolve = resolve;
  });
  dialog.returnValue = '';
  if (typeof dialog.showModal === 'function') {
    dialog.showModal();
  } else {
    dialog.setAttribute('open', '');
  }
  cancel?.focus();
  return promise;
}

document.addEventListener(
  'submit',
  (event) => {
    const target = event.target;
    if (!(target instanceof HTMLFormElement)) return;
    const message = target.dataset.confirm;
    if (!message) return;
    if (confirmingForm === target) return;
    event.preventDefault();
    const submitter = event.submitter;
    void confirmAction(message, {
      actionLabel: target.dataset.confirmAction || 'Confirm',
    }).then((confirmed) => {
      if (!confirmed) return;
      confirmingForm = target;
      try {
        if (typeof target.requestSubmit === 'function') {
          const submitterEl =
            submitter instanceof HTMLButtonElement || submitter instanceof HTMLInputElement
              ? submitter
              : undefined;
          target.requestSubmit(submitterEl);
        } else {
          target.submit();
        }
      } finally {
        confirmingForm = null;
      }
    });
  },
  true,
);

declare global {
  interface Window {
    leditConfirm?: (message: string, options?: ConfirmOptions) => Promise<boolean>;
  }
}
window.leditConfirm = (message, options) => confirmAction(message, options);

// ---------------------------------------------------------------------------
// Sidebar navigation filter
// ---------------------------------------------------------------------------

const navFilter = document.querySelector<HTMLInputElement>('[data-nav-filter]');
const dsFilter = document.querySelector<HTMLInputElement>('[data-datasource-filter]');
const primaryNav = document.querySelector<HTMLElement>('#primary-nav');

function applyNavFilter(): void {
  if (!primaryNav) return;
  const q = (navFilter?.value ?? '').trim().toLowerCase();
  const dq = (dsFilter?.value ?? '').trim().toLowerCase();
  const details = Array.from(
    primaryNav.querySelectorAll<HTMLDetailsElement>('details.nav-datasources'),
  );
  details.forEach((el) => {
    const summary = el.querySelector<HTMLElement>('summary');
    const links = Array.from(el.querySelectorAll<HTMLAnchorElement>('.nav-submenu a'));
    const summaryMatch = q !== '' && (summary?.textContent ?? '').toLowerCase().includes(q);
    let anyNavMatch = false;
    let anyVisible = false;
    links.forEach((a) => {
      const text = (a.textContent ?? '').toLowerCase();
      const navMatch = q === '' || summaryMatch || text.includes(q);
      const dsMatch = dq === '' || text.includes(dq);
      if (navMatch) anyNavMatch = true;
      const visible = navMatch && dsMatch;
      a.hidden = !visible;
      if (visible) anyVisible = true;
    });
    const hideDetails = q !== '' && !summaryMatch && !anyNavMatch;
    el.hidden = hideDetails;
    if (!el.hidden && (summaryMatch || (q !== '' && anyNavMatch))) {
      el.open = true;
    }
    el.querySelectorAll<HTMLElement>('[data-datasource-group]').forEach((group) => {
      const groupLinks = Array.from(group.querySelectorAll<HTMLAnchorElement>('a'));
      group.hidden = !groupLinks.some((a) => !a.hidden);
    });
    const empty = el.querySelector<HTMLElement>('[data-datasource-empty]');
    if (empty) {
      empty.hidden = !(dq !== '' && !hideDetails && !anyVisible);
    }
  });

  const direct = Array.from(primaryNav.children) as HTMLElement[];
  const topLinks = direct.filter(
    (el): el is HTMLAnchorElement =>
      el instanceof HTMLAnchorElement && el.classList.contains('nav-link'),
  );
  topLinks.forEach((a) => {
    a.hidden = q !== '' && !(a.textContent ?? '').toLowerCase().includes(q);
  });

  const labels = direct.filter((el) => el.classList.contains('nav-label'));
  labels.forEach((label) => {
    if (!q) {
      label.hidden = false;
      return;
    }
    const start = direct.indexOf(label) + 1;
    let hasVisible = false;
    for (let i = start; i < direct.length; i++) {
      const el = direct[i];
      if (el.classList.contains('nav-label')) break;
      if (
        el instanceof HTMLAnchorElement &&
        el.classList.contains('nav-link') &&
        !el.hidden
      ) {
        hasVisible = true;
        break;
      }
      if (el instanceof HTMLDetailsElement && !el.hidden) {
        hasVisible = true;
        break;
      }
    }
    label.hidden = !hasVisible;
  });

  const empty = primaryNav.querySelector<HTMLElement>('[data-nav-empty]');
  if (empty) {
    const anyVisible =
      topLinks.some((a) => !a.hidden) || details.some((el) => !el.hidden);
    empty.hidden = !(q !== '' && !anyVisible);
  }
}

navFilter?.addEventListener('input', applyNavFilter);
navFilter?.addEventListener('keydown', (event) => {
  if (event.key === 'Escape') {
    navFilter.value = '';
    applyNavFilter();
    navFilter.blur();
  }
});

dsFilter?.addEventListener('input', applyNavFilter);
dsFilter?.addEventListener('keydown', (event) => {
  if (event.key === 'Escape') {
    event.preventDefault();
    dsFilter.value = '';
    applyNavFilter();
    dsFilter.blur();
  }
});

// ---------------------------------------------------------------------------
// Live previews: debounced PNG previews for datasource + matrix forms
// ---------------------------------------------------------------------------

interface CellTheme {
  accent?: string;
  text?: string;
  background?: string;
  font_size?: number;
}

interface Binding {
  row: number;
  col: number;
  source_type?: string;
  source_id?: number;
  theme?: CellTheme;
}

interface BindingOption {
  id: number;
  label: string;
}

const PREVIEW_SIZE = 256;
const DEBOUNCE_MS = 300;

function debounce(fn: () => void, ms: number): () => void {
  let timer: number | undefined;
  return () => {
    window.clearTimeout(timer);
    timer = window.setTimeout(fn, ms);
  };
}

const previewSeq = new WeakMap<HTMLFormElement, number>();

function previewImage(form: HTMLFormElement): HTMLImageElement | null {
  return (
    form.querySelector<HTMLImageElement>('[data-live-preview-img]') ??
    document.querySelector<HTMLImageElement>('[data-live-preview-img]')
  );
}

function previewStatus(img: HTMLImageElement): HTMLElement {
  let status = img.parentElement?.querySelector<HTMLElement>('[data-preview-status]');
  if (!status) {
    status = document.createElement('div');
    status.dataset.previewStatus = '';
    status.className = 'preview-status';
    status.setAttribute('role', 'status');
    status.setAttribute('aria-live', 'polite');
    const spinner = document.createElement('span');
    spinner.className = 'preview-spinner';
    spinner.setAttribute('aria-hidden', 'true');
    const text = document.createElement('span');
    text.dataset.previewStatusText = '';
    status.appendChild(spinner);
    status.appendChild(text);
    img.insertAdjacentElement('afterend', status);
  }
  return status;
}

function setPreviewState(
  form: HTMLFormElement,
  img: HTMLImageElement,
  state: 'loading' | 'error' | 'ok',
  message = '',
): void {
  const status = previewStatus(img);
  status.dataset.state = state;
  const text = status.querySelector<HTMLElement>('[data-preview-status-text]');
  if (state === 'ok') {
    status.hidden = true;
    if (text) text.textContent = '';
    img.classList.remove('preview-stale');
    form.dataset.previewValid = 'true';
    form.dataset.previewState = 'ok';
    return;
  }
  status.hidden = false;
  if (state === 'loading') {
    if (text) text.textContent = 'Updating preview\u2026';
    img.classList.remove('preview-stale');
    form.dataset.previewValid = 'false';
    form.dataset.previewState = 'loading';
  } else {
    if (text) {
      text.textContent =
        message || 'Preview unavailable \u2014 check the settings above and try again.';
    }
    img.classList.add('preview-stale');
    form.dataset.previewValid = 'false';
    form.dataset.previewState = 'error';
  }
}

async function postPreview(
  form: HTMLFormElement,
  endpoint: string,
  data: FormData,
): Promise<void> {
  const img = previewImage(form);
  if (!img) return;
  const seq = (previewSeq.get(form) ?? 0) + 1;
  previewSeq.set(form, seq);
  setPreviewState(form, img, 'loading');
  try {
    const res = await fetch(endpoint, {
      method: 'POST',
      body: data,
      credentials: 'same-origin',
    });
    if (previewSeq.get(form) !== seq) return;
    if (!res.ok) {
      setPreviewState(form, img, 'error');
      return;
    }
    const blob = await res.blob();
    if (previewSeq.get(form) !== seq) return;
    if (img.dataset.objectUrl) URL.revokeObjectURL(img.dataset.objectUrl);
    const objectUrl = URL.createObjectURL(blob);
    img.dataset.objectUrl = objectUrl;
    img.src = objectUrl;
    setPreviewState(form, img, 'ok');
  } catch {
    if (previewSeq.get(form) !== seq) return;
    setPreviewState(form, img, 'error');
  }
}

// Datasource forms (token/url/name/config) -> /admin/preview/datasource
const liveForms = document.querySelectorAll<HTMLFormElement>(
  '[data-live-preview-form]:not([data-matrix-editor])',
);
liveForms.forEach((form) => {
  const endpoint = form.dataset.previewEndpoint ?? '/admin/preview/datasource';
  const type = form.dataset.previewType ?? '';
  const schedule = debounce(() => {
    const data = new FormData(form);
    if (type) data.set('type', type);
    data.set('w', String(PREVIEW_SIZE));
    data.set('h', String(PREVIEW_SIZE));
    void postPreview(form, endpoint, data);
  }, DEBOUNCE_MS);
  form.addEventListener('input', schedule);
  form.addEventListener('change', schedule);
  // Initial render (edit pages show the saved source immediately)
  window.setTimeout(schedule, 400);
});

// Countdown form: show the completion message input only for completion=message.
document
  .querySelectorAll<HTMLSelectElement>('[data-completion-select]')
  .forEach((select) => {
    const message = select
      .closest('form')
      ?.querySelector<HTMLElement>('[data-completion-message]');
    if (!message) return;
    const sync = (): void => {
      message.style.display = select.value === 'message' ? '' : 'none';
    };
    select.addEventListener('change', sync);
    sync();
  });

// ---------------------------------------------------------------------------
// Matrix layout editor: grid selectors -> bindings JSON -> live composite preview
// ---------------------------------------------------------------------------

const matrixForm = document.querySelector<HTMLFormElement>('[data-matrix-editor]');
if (matrixForm) {
  const opts =
    (window as unknown as { BINDING_OPTS?: Record<string, BindingOption[]> }).BINDING_OPTS ?? {};
  const grid = matrixForm.querySelector<HTMLElement>('[data-matrix-grid]');
  const bindingsInput = matrixForm.querySelector<HTMLInputElement>('[name="bindings"]');
  const rowsInput = matrixForm.querySelector<HTMLInputElement>('[name="rows"]');
  const colsInput = matrixForm.querySelector<HTMLInputElement>('[name="cols"]');
  const warning = matrixForm.querySelector<HTMLElement>('[data-matrix-warning]');
  const templateBtn = matrixForm.querySelector<HTMLButtonElement>('[data-matrix-template]');
  const endpoint = matrixForm.dataset.previewEndpoint ?? '/admin/preview/matrix';

  if (grid && bindingsInput && rowsInput && colsInput) {
    let bindings: Binding[] = [];
    try {
      bindings = JSON.parse(bindingsInput.value || '[]');
    } catch {
      bindings = [];
    }

    const bindingAt = (row: number, col: number): Binding | undefined =>
      bindings.find((b) => b.row === row && b.col === col);

    const dimsValid = (): boolean => {
      const r = Number(rowsInput.value);
      const c = Number(colsInput.value);
      const ok =
        Number.isInteger(r) &&
        Number.isInteger(c) &&
        r >= 1 &&
        r <= 8 &&
        c >= 1 &&
        c <= 8;
      if (warning) warning.style.display = ok ? 'none' : 'block';
      matrixForm.dataset.previewDimsValid = ok ? 'true' : 'false';
      if (!ok) matrixForm.dataset.previewValid = 'false';
      return ok;
    };

    const schedulePreview = debounce(() => {
      if (matrixForm.dataset.previewDimsValid === 'false') return;
      const data = new FormData(matrixForm);
      data.set('w', String(PREVIEW_SIZE));
      data.set('h', String(PREVIEW_SIZE));
      void postPreview(matrixForm, endpoint, data);
    }, DEBOUNCE_MS);

    const hexRe = /^#?[0-9a-fA-F]{6}$/;
    const isValidHex = (s: string): boolean => hexRe.test(s);
    const normalizeHex = (s: string): string => (s.startsWith('#') ? s : `#${s}`).toLowerCase();

    const syncBindingsInput = (): void => {
      bindingsInput.value = JSON.stringify(bindings);
    };

    const readThemeFromCell = (
      toggle: HTMLInputElement,
      accentEl: HTMLInputElement,
      textEl: HTMLInputElement,
      bgEl: HTMLInputElement,
      fontEl: HTMLInputElement,
    ): CellTheme | undefined => {
      if (!toggle.checked) return undefined;
      const theme: CellTheme = {};
      const a = accentEl.value.trim();
      if (a && isValidHex(a)) theme.accent = normalizeHex(a);
      const t = textEl.value.trim();
      if (t && isValidHex(t)) theme.text = normalizeHex(t);
      const bg = bgEl.value.trim();
      if (bg && isValidHex(bg)) theme.background = normalizeHex(bg);
      const f = fontEl.value.trim();
      if (f !== '') {
        const n = Number(f);
        if (!Number.isNaN(n) && n > 0 && n <= 100) theme.font_size = n;
      }
      if (Object.keys(theme).length === 0) return {};
      return theme;
    };

    const renderGrid = (): void => {
      const rows = Number(rowsInput.value);
      const cols = Number(colsInput.value);
      grid.innerHTML = '';
      const types = Object.keys(opts).sort();
      for (let r = 0; r < rows; r++) {
        const rowEl = document.createElement('div');
        rowEl.className = 'd-flex gap-2 mb-2 align-items-start flex-wrap';
        const badge = document.createElement('span');
        badge.className = 'badge bg-secondary mt-2';
        badge.textContent = `R${r + 1}`;
        rowEl.appendChild(badge);
        for (let c = 0; c < cols; c++) {
          const cur = bindingAt(r, c);
          const cellWrap = document.createElement('div');
          cellWrap.className = 'flex-grow-1 d-flex flex-column gap-1 border rounded p-2';
          cellWrap.style.minWidth = '160px';

          const sel = document.createElement('select');
          sel.className = 'form-select form-select-sm';
          sel.id = `cell-${r}-${c}-source`;
          const selLabel = document.createElement('label');
          selLabel.className = 'form-label small mb-0';
          selLabel.htmlFor = sel.id;
          selLabel.textContent = `Cell ${r + 1},${c + 1}`;
          const unbound = document.createElement('option');
          unbound.value = '';
          unbound.textContent = 'unbound';
          sel.appendChild(unbound);
          for (const t of types) {
            const grp = document.createElement('optgroup');
            grp.label = t;
            for (const o of opts[t] ?? []) {
              const opt = document.createElement('option');
              opt.value = `${t}:${o.id}`;
              opt.textContent = o.label;
              grp.appendChild(opt);
            }
            sel.appendChild(grp);
          }
          if (cur?.source_type !== undefined && cur.source_id !== undefined) {
            sel.value = `${cur.source_type}:${cur.source_id}`;
          }

          // Theme controls
          const themeToggle = document.createElement('input');
          themeToggle.type = 'checkbox';
          themeToggle.className = 'form-check-input';
          themeToggle.id = `cell-${r}-${c}-custom-theme`;
          const themeToggleLabel = document.createElement('label');
          themeToggleLabel.className = 'form-check-label small';
          themeToggleLabel.htmlFor = themeToggle.id;
          themeToggleLabel.textContent = 'custom theme';
          const toggleWrap = document.createElement('div');
          toggleWrap.className = 'form-check';
          toggleWrap.appendChild(themeToggle);
          toggleWrap.appendChild(themeToggleLabel);

          const themePanel = document.createElement('div');
          themePanel.className = 'd-flex flex-column gap-1';
          themePanel.style.display = 'none';

          const makeColorInput = (labelText: string, idSuffix: string, initial: string): HTMLInputElement => {
            const wrap = document.createElement('div');
            wrap.className = 'd-flex align-items-center gap-1';
            const lab = document.createElement('label');
            lab.className = 'form-label small mb-0';
            lab.textContent = labelText;
            lab.htmlFor = `cell-${r}-${c}-${idSuffix}`;
            const inp = document.createElement('input');
            inp.type = 'color';
            inp.className = 'form-control form-control-color';
            inp.id = `cell-${r}-${c}-${idSuffix}`;
            inp.value = initial && isValidHex(initial) ? normalizeHex(initial) : '#000000';
            // store actual emptiness via dataset when user hasn't set? Instead keep value but only serialize non-empty when toggle checked and value differs from default? We'll track whether theme had the field.
            wrap.appendChild(lab);
            wrap.appendChild(inp);
            themePanel.appendChild(wrap);
            return inp;
          };

          const hasTheme = !!cur?.theme;
          const accentInput = makeColorInput('Accent', 'accent', cur?.theme?.accent ?? '');
          const textInput = makeColorInput('Text', 'text', cur?.theme?.text ?? '');
          const bgInput = makeColorInput('Background', 'bg', cur?.theme?.background ?? '');

          // For color inputs, if original theme didn't have the field, mark as untouched so we can skip serializing default #000000
          if (!cur?.theme?.accent) accentInput.dataset.touched = 'false';
          else accentInput.dataset.touched = 'true';
          if (!cur?.theme?.text) textInput.dataset.touched = 'false';
          else textInput.dataset.touched = 'true';
          if (!cur?.theme?.background) bgInput.dataset.touched = 'false';
          else bgInput.dataset.touched = 'true';
          [accentInput, textInput, bgInput].forEach((el) => {
            el.addEventListener('input', () => {
              el.dataset.touched = 'true';
            });
          });

          const fontWrap = document.createElement('div');
          fontWrap.className = 'd-flex align-items-center gap-1';
          const fontLabel = document.createElement('label');
          fontLabel.className = 'form-label small mb-0';
          fontLabel.textContent = 'Font size';
          fontLabel.htmlFor = `cell-${r}-${c}-font-size`;
          const fontInput = document.createElement('input');
          fontInput.type = 'number';
          fontInput.className = 'form-control form-control-sm';
          fontInput.id = `cell-${r}-${c}-font-size`;
          fontInput.min = '1';
          fontInput.max = '100';
          fontInput.step = 'any';
          fontInput.placeholder = 'inherit';
          if (cur?.theme?.font_size) fontInput.value = String(cur.theme.font_size);
          fontWrap.appendChild(fontLabel);
          fontWrap.appendChild(fontInput);
          themePanel.appendChild(fontWrap);

          themeToggle.checked = hasTheme;
          themePanel.style.display = hasTheme ? 'flex' : 'none';
          themeToggle.addEventListener('change', () => {
            themePanel.style.display = themeToggle.checked ? 'flex' : 'none';
            syncCellBinding();
          });

          const buildThemeForSerialize = (): CellTheme | undefined => {
            if (!themeToggle.checked) return undefined;
            const theme: CellTheme = {};
            if (accentInput.dataset.touched === 'true' && isValidHex(accentInput.value)) theme.accent = normalizeHex(accentInput.value);
            if (textInput.dataset.touched === 'true' && isValidHex(textInput.value)) theme.text = normalizeHex(textInput.value);
            if (bgInput.dataset.touched === 'true' && isValidHex(bgInput.value)) theme.background = normalizeHex(bgInput.value);
            const f = fontInput.value.trim();
            if (f !== '') {
              const n = Number(f);
              if (!Number.isNaN(n) && n > 0 && n <= 100) theme.font_size = n;
            }
            // When toggle checked but no fields set, emit empty object so server sees theme present (omitempty will drop empty strings but keep {}); use {} to indicate custom theme with defaults
            if (Object.keys(theme).length === 0) return {};
            return theme;
          };

          const syncCellBinding = (): void => {
            const [t, idStr] = sel.value.split(':');
            // Remove existing binding for this cell
            const existing = bindings.find((b) => b.row === r && b.col === c);
            const theme = buildThemeForSerialize();
            bindings = bindings.filter((b) => !(b.row === r && b.col === c));
            if (t && idStr) {
              const nb: Binding = { row: r, col: c, source_type: t, source_id: Number(idStr) };
              if (theme !== undefined) nb.theme = theme;
              bindings.push(nb);
            } else if (theme !== undefined) {
              // No source but theme alone? Don't create binding without source - keep no entry
              // If we want to keep theme for empty cell, we could, but spec says theme on binding object; unbound cells have no binding so no theme
            } else if (existing && !t) {
              // unbound, nothing to push
            }
            // If theme changed but no source selected, update existing if present
            syncBindingsInput();
            schedulePreview();
          };

          sel.addEventListener('change', syncCellBinding);
          accentInput.addEventListener('input', syncCellBinding);
          accentInput.addEventListener('change', syncCellBinding);
          textInput.addEventListener('input', syncCellBinding);
          textInput.addEventListener('change', syncCellBinding);
          bgInput.addEventListener('input', syncCellBinding);
          bgInput.addEventListener('change', syncCellBinding);
          fontInput.addEventListener('input', syncCellBinding);
          fontInput.addEventListener('change', syncCellBinding);

          cellWrap.appendChild(selLabel);
          cellWrap.appendChild(sel);
          cellWrap.appendChild(toggleWrap);
          cellWrap.appendChild(themePanel);
          rowEl.appendChild(cellWrap);
        }
        grid.appendChild(rowEl);
      }
    };

    const refresh = (): void => {
      if (dimsValid()) {
        renderGrid();
        schedulePreview();
      }
    };

    rowsInput.addEventListener('input', refresh);
    colsInput.addEventListener('input', refresh);

    templateBtn?.addEventListener('click', async () => {
      if (
        matrixForm.dataset.previewDimsValid === 'false' ||
        matrixForm.dataset.previewValid === 'false'
      ) {
        showToast('Fix the layout dimensions or preview errors before exporting.', 'warn');
        return;
      }
      const data = new FormData(matrixForm);
      data.set('w', String(PREVIEW_SIZE));
      data.set('h', String(PREVIEW_SIZE));
      data.set('template', '1');
      templateBtn.disabled = true;
      templateBtn.setAttribute('aria-busy', 'true');
      try {
        const res = await fetch(endpoint, { method: 'POST', body: data });
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const blob = await res.blob();
        const a = document.createElement('a');
        const url = URL.createObjectURL(blob);
        a.href = url;
        a.download = 'matrix-template.png';
        a.click();
        window.setTimeout(() => URL.revokeObjectURL(url), 1000);
      } catch {
        showToast('Template export failed. Try again.', 'error');
      } finally {
        templateBtn.disabled = false;
        templateBtn.removeAttribute('aria-busy');
      }
    });

    refresh();
    window.setTimeout(schedulePreview, 400);
  }
}

// ---------------------------------------------------------------------------
// Test-action buttons (Custom API): POST the form to the test endpoint and
// surface the extracted rows or the error.
// ---------------------------------------------------------------------------
document.querySelectorAll<HTMLFormElement>('[data-test-endpoint]').forEach((form) => {
  const btn = form.querySelector<HTMLButtonElement>('[data-test-action]');
  const result = form.querySelector<HTMLElement>('[data-test-result]');
  if (!btn || !result) return;
  btn.addEventListener('click', async () => {
    result.textContent = 'Testing\u2026';
    result.className = 'mb-3 alert alert-info';
    btn.disabled = true;
    btn.setAttribute('aria-busy', 'true');
    try {
      const res = await fetch(form.dataset.testEndpoint ?? '', { method: 'POST', body: new FormData(form) });
      const json = (await res.json().catch(() => ({}))) as {
        ok?: boolean;
        error?: string;
        title?: string;
        rows?: { label: string; value: string }[];
      };
      if (json.ok) {
        const lines = (json.rows ?? []).map((r) => `${r.label}: ${r.value}`);
        result.textContent = json.title && json.title !== ''
          ? `${json.title}\n${lines.join('\n')}`
          : lines.join('\n') || 'OK';
        result.className = 'mb-3 alert alert-success';
      } else {
        result.textContent = json.error ?? 'Test failed';
        result.className = 'mb-3 alert alert-danger';
      }
    } catch {
      result.textContent = 'Request failed';
      result.className = 'mb-3 alert alert-danger';
    } finally {
      btn.disabled = false;
      btn.removeAttribute('aria-busy');
    }
  });
});

// ---------------------------------------------------------------------------
// Copy to clipboard + secret visibility controls
// ---------------------------------------------------------------------------

async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // Fall back to the selection-based copy below.
  }
  try {
    const area = document.createElement('textarea');
    area.value = text;
    area.setAttribute('readonly', '');
    area.style.position = 'fixed';
    area.style.opacity = '0';
    document.body.appendChild(area);
    area.select();
    const ok = document.execCommand('copy');
    area.remove();
    return ok;
  } catch {
    return false;
  }
}

const copyTimers = new WeakMap<HTMLButtonElement, number>();

function showCopyFeedback(button: HTMLButtonElement, ok: boolean): void {
  const original = button.dataset.copyLabel ?? button.textContent?.trim() ?? 'Copy';
  button.dataset.copyLabel = original;
  button.textContent = ok ? 'Copied!' : 'Copy failed';
  button.classList.toggle('copied', ok);
  const existing = copyTimers.get(button);
  if (existing) window.clearTimeout(existing);
  const timer = window.setTimeout(() => {
    button.textContent = button.dataset.copyLabel ?? 'Copy';
    button.classList.remove('copied');
    copyTimers.delete(button);
  }, 1600);
  copyTimers.set(button, timer);
}

document.addEventListener('click', (event) => {
  const target = event.target as HTMLElement | null;
  if (!target) return;
  const copyBtn = target.closest<HTMLButtonElement>('[data-copy]');
  if (copyBtn) {
    const value = copyBtn.dataset.copyValue ?? '';
    if (!value) return;
    void copyText(value).then((ok) => showCopyFeedback(copyBtn, ok));
    return;
  }
  const secretBtn = target.closest<HTMLButtonElement>('[data-secret-toggle]');
  if (secretBtn) {
    const selector = secretBtn.dataset.secretTarget;
    const container = selector ? document.querySelector<HTMLElement>(selector) : null;
    if (!container) return;
    const masked = container.classList.toggle('secret-masked');
    secretBtn.setAttribute('aria-pressed', String(!masked));
    secretBtn.textContent = masked ? 'Show tokens' : 'Hide tokens';
  }
});

// ---------------------------------------------------------------------------
// Sortable / filterable tables
// ---------------------------------------------------------------------------

function cellText(row: HTMLTableRowElement, index: number): string {
  const cell = row.cells[index];
  return cell ? (cell.textContent ?? '').trim() : '';
}

function sortValue(text: string, type: string): number | string {
  if (type === 'number') {
    const n = Number.parseFloat(text.replace(/[^0-9.-]+/g, ''));
    return Number.isNaN(n) ? Number.NEGATIVE_INFINITY : n;
  }
  return text.toLowerCase();
}

function applyTableState(table: HTMLTableElement): void {
  const tbody = table.tBodies[0];
  if (!tbody) return;
  const sortKey = table.dataset.sortKey;
  if (sortKey) {
    const button = table.querySelector<HTMLButtonElement>(
      `thead [data-sort="${sortKey}"]`,
    );
    const th = button?.closest('th');
    const index = th?.parentElement
      ? Array.from(th.parentElement.children).indexOf(th)
      : -1;
    if (index >= 0) {
      const type = button?.dataset.sortType ?? 'text';
      const dir = table.dataset.sortDir === 'asc' ? 1 : -1;
      const rows = Array.from(tbody.rows).filter(
        (row) =>
          !row.hasAttribute('data-empty') && !row.hasAttribute('data-filter-empty'),
      );
      rows.sort((a, b) => {
        const va = sortValue(cellText(a, index), type);
        const vb = sortValue(cellText(b, index), type);
        if (va < vb) return -1 * dir;
        if (va > vb) return 1 * dir;
        return 0;
      });
      rows.forEach((row) => tbody.appendChild(row));
    }
  }

  table
    .querySelectorAll<HTMLButtonElement>('thead [data-sort]')
    .forEach((button) => {
      const th = button.closest('th');
      const active = button.dataset.sort === sortKey;
      if (th) {
        th.setAttribute(
          'aria-sort',
          active ? (table.dataset.sortDir === 'asc' ? 'ascending' : 'descending') : 'none',
        );
      }
      button.dataset.sorted = active ? (table.dataset.sortDir === 'asc' ? 'asc' : 'desc') : '';
    });

  const filterInput = table.id
    ? document.querySelector<HTMLInputElement>(`[data-table-filter="${table.id}"]`)
    : null;
  const query = (filterInput?.value ?? '').trim().toLowerCase();
  const dataRows = Array.from(tbody.rows).filter(
    (row) =>
      !row.hasAttribute('data-empty') && !row.hasAttribute('data-filter-empty'),
  );
  let visible = 0;
  dataRows.forEach((row) => {
    const match = query === '' || (row.textContent ?? '').toLowerCase().includes(query);
    row.hidden = !match;
    if (match) visible++;
  });
  const dataEmptyRow = tbody.querySelector<HTMLTableRowElement>('[data-empty]');
  if (dataEmptyRow) dataEmptyRow.hidden = dataRows.length > 0;
  const filterEmptyRow = tbody.querySelector<HTMLTableRowElement>('[data-filter-empty]');
  if (filterEmptyRow) {
    filterEmptyRow.hidden = !(dataRows.length > 0 && query !== '' && visible === 0);
  }
}

function initTableTools(): void {
  document.querySelectorAll<HTMLTableElement>('table[data-sortable]').forEach((table) => {
    if (table.dataset.sortBound === 'true') {
      applyTableState(table);
      return;
    }
    table.dataset.sortBound = 'true';
    table.addEventListener('click', (event) => {
      const target = event.target as HTMLElement;
      const button = target.closest<HTMLButtonElement>('thead [data-sort]');
      if (!button || !table.contains(button)) return;
      const key = button.dataset.sort ?? '';
      if (!key) return;
      if (table.dataset.sortKey === key) {
        table.dataset.sortDir = table.dataset.sortDir === 'asc' ? 'desc' : 'asc';
      } else {
        table.dataset.sortKey = key;
        table.dataset.sortDir = 'asc';
      }
      applyTableState(table);
    });
    applyTableState(table);
  });

  document.querySelectorAll<HTMLInputElement>('[data-table-filter]').forEach((input) => {
    if (input.dataset.filterBound === 'true') return;
    input.dataset.filterBound = 'true';
    const tableId = input.dataset.tableFilter;
    const table = tableId ? document.getElementById(tableId) : null;
    if (!(table instanceof HTMLTableElement)) return;
    input.addEventListener('input', () => applyTableState(table));
  });
}
initTableTools();

// ---------------------------------------------------------------------------
// Partial refresh for live tables (devices, discovered devices)
// ---------------------------------------------------------------------------

function initAutoRefresh(): void {
  document.querySelectorAll<HTMLElement>('[data-auto-refresh]').forEach((region) => {
    if (region.dataset.autoRefreshBound === 'true') return;
    region.dataset.autoRefreshBound = 'true';
    const interval = Math.max(1000, Number(region.dataset.autoRefresh) || 15000);
    const key = region.dataset.refreshKey ?? '';
    const url = region.dataset.refreshUrl || window.location.href;
    let busy = false;
    let failures = 0;

    const refresh = async (): Promise<void> => {
      if (busy || document.hidden) return;
      if (region.contains(document.activeElement)) return;
      if (document.querySelector('dialog[open]')) return;
      busy = true;
      region.setAttribute('aria-busy', 'true');
      try {
        const res = await fetch(url, {
          credentials: 'same-origin',
          headers: { Accept: 'text/html' },
        });
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const html = await res.text();
        if (document.hidden) return;
        if (region.contains(document.activeElement)) return;
        if (document.querySelector('dialog[open]')) return;
        const doc = new DOMParser().parseFromString(html, 'text/html');
        const fresh = key
          ? doc.querySelector<HTMLElement>(`[data-refresh-key="${key}"]`)
          : doc.querySelector<HTMLElement>('[data-auto-refresh]');
        if (!fresh) throw new Error('Refresh region missing');
        region.innerHTML = fresh.innerHTML;
        failures = 0;
        const table = region.closest('table');
        if (table instanceof HTMLTableElement && table.hasAttribute('data-sortable')) {
          applyTableState(table);
        }
      } catch {
        // Transient failure: keep the rows already on screen, warn once if it persists.
        failures += 1;
        if (failures === 2) {
          showToast('Live table could not refresh. Retrying automatically…', 'warn');
        }
      } finally {
        region.removeAttribute('aria-busy');
        busy = false;
      }
    };

    window.setInterval(() => {
      void refresh();
    }, interval);
  });
}
initAutoRefresh();
