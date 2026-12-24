import './styles.css';

const imgEl = document.getElementById('media-display') as HTMLImageElement | null;
const videoEl = document.getElementById('video-display') as HTMLVideoElement | null;
const statusEl = document.getElementById('status-text');
const sourceEl = document.getElementById('source-label');
const nextEl = document.getElementById('next-label');
const canvas = document.getElementById('matrix-overlay') as HTMLCanvasElement | null;
const clockEl = document.getElementById('clock-overlay');
const marqueeEl = document.getElementById('marquee-text');
const waitingEl = document.getElementById('feed-waiting');
const btnRefresh = document.getElementById('btn-refresh') as HTMLButtonElement | null;
const btnRetry = document.getElementById('btn-retry') as HTMLButtonElement | null;
const feedPage = document.querySelector<HTMLElement>('[data-feed-page]');
const devicePreview = document.querySelector<HTMLElement>('[data-device-preview]');
const deviceSelect = document.querySelector<HTMLSelectElement>('[data-device-select]');
const staleRow = document.getElementById('stale-row');
const staleText = document.getElementById('stale-text');
const feedLayout = document.querySelector<HTMLElement>('.feed-layout');
const isEink = document.body.classList.contains('eink-mode');
let ws: WebSocket | null = null;
let reconnectAttempts = 0;
let reconnectTimer: number | undefined;
let paused = false;
let fallbackFullscreen = false;
let clockInterval: number | undefined;
let autoRefreshInterval: number | undefined;

// Resolve the WebSocket endpoint: a device preview page always targets its
// device; the feed page honors the device selector (0 = shared /ws/feed).
function feedEndpoint(): string {
  if (devicePreview?.dataset.deviceId) return `/ws/device/${devicePreview.dataset.deviceId}/preview`;
  if (deviceSelect && deviceSelect.value !== '0') return `/ws/device/${deviceSelect.value}/preview`;
  return '/ws/feed';
}

function setStatus(text: string, state?: string): void {
  if (!statusEl) return;
  statusEl.textContent = text;
  const lower = text.toLowerCase();
  statusEl.dataset.state =
    state ??
    (lower.includes('receiv') ? 'receiving' :
      lower.includes('connect') ? 'connecting' :
        lower.includes('disconnect') || lower.includes('fail') ? 'error' : 'idle');
  if (btnRetry && state !== undefined) {
    const failed = lower.includes('reconnect') || lower.includes('fail') || lower.includes('disconnect');
    btnRetry.hidden = !failed;
  }
}

function updateClock(): void {
  if (!clockEl) return;
  const now = new Date();
  clockEl.textContent = `${String(now.getHours()).padStart(2, '0')}:${String(now.getMinutes()).padStart(2, '0')}:${String(now.getSeconds()).padStart(2, '0')}`;
}

function drawMatrix(displayWidth: number): void {
  if (!canvas || isEink) return;
  const size = Math.max(160, Math.min(displayWidth, 720));
  canvas.width = size; canvas.height = size;
  const ctx = canvas.getContext('2d');
  if (!ctx) return;
  const cell = size / 64;
  ctx.strokeStyle = 'rgba(183, 255, 53, .12)'; ctx.lineWidth = .5;
  for (let i = 0; i <= 64; i++) {
    ctx.beginPath(); ctx.moveTo(i * cell, 0); ctx.lineTo(i * cell, size); ctx.stroke();
    ctx.beginPath(); ctx.moveTo(0, i * cell); ctx.lineTo(size, i * cell); ctx.stroke();
  }
}

function revealMedia(): void {
  if (waitingEl) waitingEl.hidden = true;
}

function showImage(format: string, image: string): void {
  if (!imgEl || !videoEl) return;
  videoEl.pause(); videoEl.style.display = 'none';
  imgEl.classList.add('fade-out'); imgEl.style.display = 'block';
  imgEl.src = `data:image/${format.toLowerCase()};base64,${image}`;
  imgEl.onload = () => {
    imgEl.classList.remove('fade-out');
    drawMatrix(imgEl.clientWidth || 400);
    revealMedia();
  };
  revealMedia();
}

function clearReconnectTimer(): void {
  if (reconnectTimer !== undefined) {
    window.clearTimeout(reconnectTimer);
    reconnectTimer = undefined;
  }
}

function connect(): void {
  clearReconnectTimer();
  const previous = ws;
  if (previous) {
    previous.onclose = null;
    previous.onerror = null;
    try { previous.close(); } catch { /* already closed */ }
  }
  const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
  const socket = new WebSocket(`${protocol}//${window.location.host}${feedEndpoint()}`);
  ws = socket;
  setStatus('Connecting', 'connecting');
  socket.onopen = () => {
    if (ws !== socket) return;
    reconnectAttempts = 0;
    setStatus('Connected', 'connected');
  };
  socket.onmessage = (event) => {
    if (ws !== socket) return;
    try {
      const msg = JSON.parse(event.data) as { source?: string; next?: string; format?: string; image?: string; stale?: boolean; stale_age?: number };
      if (msg.source) {
        if (sourceEl) sourceEl.textContent = msg.source;
        if (marqueeEl) marqueeEl.textContent = ` ${msg.source}  /  LEDit LIVE FEED `;
      }
      if (msg.next && nextEl) nextEl.textContent = `NEXT  ${msg.next}`;
      if (msg.stale && staleRow && staleText) {
        staleRow.hidden = false;
        staleText.textContent = `STALE (${msg.stale_age ?? 0} s)`;
      } else if (staleRow) {
        staleRow.hidden = true;
      }
      if (msg.format && msg.image) {
        if (msg.format === 'MP4' && videoEl && imgEl) {
          imgEl.style.display = 'none'; videoEl.style.display = 'block';
          videoEl.src = `data:video/mp4;base64,${msg.image}`;
          void videoEl.play().catch(() => {});
          drawMatrix(videoEl.clientWidth || 400);
          revealMedia();
        } else {
          showImage(msg.format, msg.image);
        }
      }
      setStatus('Receiving', 'receiving');
      if (btnRetry) btnRetry.hidden = true;
    } catch {
      // Ignore malformed frames and keep the connection alive.
    }
  };
  socket.onclose = () => {
    if (ws !== socket) return;
    ws = null;
    setStatus('Disconnected', 'error');
    if (sourceEl) sourceEl.textContent = '--';
    if (reconnectAttempts < 5) {
      reconnectAttempts += 1;
      const delay = Math.min(1000 * 2 ** reconnectAttempts, 30000);
      setStatus(`Reconnecting in ${Math.round(delay / 1000)}s`, 'connecting');
      if (btnRetry) btnRetry.hidden = false;
      reconnectTimer = window.setTimeout(connect, delay);
    } else {
      setStatus('Connection failed', 'error');
      if (btnRetry) btnRetry.hidden = false;
    }
  };
  socket.onerror = () => {
    if (ws === socket) socket.close();
  };
}

function send(action: 'pause' | 'resume' | 'next'): boolean {
  if (ws?.readyState === WebSocket.OPEN) {
    ws.send(JSON.stringify({ action }));
    return true;
  }
  return false;
}

btnRetry?.addEventListener('click', () => {
  reconnectAttempts = 0;
  connect();
});

// Device selector: switching reconnects to the chosen endpoint while reusing
// the status/reconnect logic. The old socket's onclose is suppressed so only
// one reconnect fires.
deviceSelect?.addEventListener('change', () => {
  reconnectAttempts = 0;
  if (sourceEl) sourceEl.textContent = 'WAITING…';
  if (nextEl) nextEl.textContent = 'NEXT —';
  if (waitingEl) waitingEl.hidden = false;
  if (imgEl) { imgEl.style.display = 'none'; imgEl.removeAttribute('src'); }
  if (staleRow) staleRow.hidden = true;
  connect();
});

const pauseBtn = document.getElementById('btn-pause');
pauseBtn?.addEventListener('click', () => {
  paused = !paused;
  pauseBtn.textContent = paused ? 'Resume' : 'Pause';
  pauseBtn.setAttribute('aria-pressed', String(paused));
  if (!send(paused ? 'pause' : 'resume')) connect();
});
document.getElementById('btn-skip')?.addEventListener('click', () => {
  if (!send('next')) connect();
});
btnRefresh?.addEventListener('click', () => {
  if (!send('next')) connect();
});

function isFullscreenActive(): boolean {
  return document.fullscreenElement !== null || fallbackFullscreen;
}

function syncFullscreenButton(active: boolean): void {
  const button = document.getElementById('btn-fullscreen');
  if (!button) return;
  button.textContent = active ? 'Exit fullscreen' : 'Fullscreen';
  button.setAttribute('aria-pressed', String(active));
}

function toggleFullscreen(): void {
  if (isFullscreenActive()) {
    if (document.fullscreenElement) {
      void document.exitFullscreen().catch(() => {});
    }
    if (fallbackFullscreen) {
      fallbackFullscreen = false;
      feedPage?.classList.remove('fullscreen-active');
      document.querySelector('[data-app-shell]')?.classList.remove('fullscreen-nav-hidden');
    }
    syncFullscreenButton(false);
    return;
  }
  if (feedLayout && typeof feedLayout.requestFullscreen === 'function' && document.fullscreenEnabled) {
    void feedLayout.requestFullscreen().then(
      () => syncFullscreenButton(true),
      () => enterFallbackFullscreen(),
    );
    return;
  }
  enterFallbackFullscreen();
}

function enterFallbackFullscreen(): void {
  fallbackFullscreen = true;
  feedPage?.classList.add('fullscreen-active');
  document.querySelector('[data-app-shell]')?.classList.add('fullscreen-nav-hidden');
  syncFullscreenButton(true);
}

document.getElementById('btn-fullscreen')?.addEventListener('click', toggleFullscreen);
document.addEventListener('fullscreenchange', () => {
  if (document.fullscreenElement) {
    syncFullscreenButton(true);
  } else if (!fallbackFullscreen) {
    syncFullscreenButton(false);
  }
});
document.addEventListener('keydown', (event) => {
  if (event.key === 'Escape' && fallbackFullscreen) {
    fallbackFullscreen = false;
    feedPage?.classList.remove('fullscreen-active');
    document.querySelector('[data-app-shell]')?.classList.remove('fullscreen-nav-hidden');
    syncFullscreenButton(false);
  }
});

if (isEink) {
  updateClock();
  autoRefreshInterval = window.setInterval(() => {
    if (!send('next')) connect();
  }, Number(document.body.dataset.einkRefresh || 30) * 1000);
  if (btnRefresh) btnRefresh.hidden = false;
} else {
  updateClock();
  clockInterval = window.setInterval(updateClock, 1000);
}

if (document.querySelector('[data-feed-page]')) connect();
window.addEventListener('beforeunload', () => {
  clearReconnectTimer();
  if (clockInterval) clearInterval(clockInterval);
  if (autoRefreshInterval) clearInterval(autoRefreshInterval);
  ws?.close();
});
