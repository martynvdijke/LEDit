"""WebSocket client: pulls frames from the server and renders them."""

import base64
import io
import json
import threading
import time

from PIL import Image, ImageDraw

from . import config
from .config import log
from .telemetry import get_telemetry

# Pillow >=10 moved LANCZOS into Image.Resampling; keep compatibility with both.
try:
    RESAMPLE = Image.Resampling.LANCZOS
except AttributeError:  # pragma: no cover
    RESAMPLE = Image.LANCZOS

# Device protocol version requested on connect. The server falls back to v1 for
# a missing/unknown version, so this is safe against older servers.
PROTOCOL_VERSION = 2

# Client spectrum tap: number of FFT bins sent (server accepts 16-32) and the
# target send rate.
SPECTRUM_BINS = 16
SPECTRUM_HZ = 20.0

# Frame `source` values that mean the audio visualizer is on screen. The
# protocol names the source "audio:visualizer"; the server's built-in visualizer
# currently renders under its display name "Audio Visualizer", so accept both.
VISUALIZER_SOURCES = ("audio:visualizer", "Audio Visualizer")


def build_ws_url(server, token):
    """Build the device WebSocket URL, opting into protocol v2."""
    return "%s/ws/device/%s?protocol=%d" % (
        server.rstrip("/"),
        token,
        PROTOCOL_VERSION,
    )


def redact_token(token_value):
    """Return a safe display form of a device token (never the raw value)."""
    if token_value is None or not str(token_value).strip():
        return "(none)"
    return "<redacted>"


def redact_url(server, token_value):
    """Build a loggable WebSocket URL with the device token redacted."""
    return "%s/ws/device/%s?protocol=%d" % (
        server.rstrip("/"),
        redact_token(token_value),
        PROTOCOL_VERSION,
    )


TEXT_MIN_FONT_SIZE = 8
TEXT_MAX_FONT_SIZE = 16


def _wrap_text_line(draw, text, font_obj, max_width):
    """Word-wrap one logical line, splitting long unbroken words as needed."""
    if not text:
        return [""]
    words = text.split()
    if not words:
        return [""]
    lines = []
    current = ""

    def width(value):
        return draw.textlength(value, font=font_obj)

    for word in words:
        if width(word) > max_width:
            if current:
                lines.append(current)
                current = ""
            chunks = []
            chunk = ""
            for ch in word:
                test = chunk + ch
                if chunk and width(test) > max_width:
                    chunks.append(chunk)
                    chunk = ch
                else:
                    chunk = test
            if chunk:
                chunks.append(chunk)
            if not chunks:
                chunks = [""]
            lines.extend(chunks[:-1])
            current = chunks[-1]
            continue
        test = word if not current else current + " " + word
        if current and width(test) > max_width:
            lines.append(current)
            current = word
        else:
            current = test
    if current:
        lines.append(current)
    return lines or [""]


def _ellipsize_text(draw, text, font_obj, max_width):
    """Truncate text to fit max_width and append an ellipsis."""
    suffix = "..."
    if draw.textlength(text + suffix, font=font_obj) <= max_width:
        return text + suffix
    trimmed = text
    while trimmed and draw.textlength(trimmed.rstrip() + suffix, font=font_obj) > max_width:
        trimmed = trimmed[:-1]
    trimmed = trimmed.rstrip()
    if trimmed:
        return trimmed + suffix
    candidate = suffix
    while candidate and draw.textlength(candidate, font=font_obj) > max_width:
        candidate = candidate[:-1]
    return candidate or "."


def _layout_text(draw, paragraphs, width, height, margin=2, min_size=TEXT_MIN_FONT_SIZE, max_size=TEXT_MAX_FONT_SIZE):
    """Fit text lines to a panel, shrinking font and ellipsizing overflow."""
    from .display import _is_fallback_font, _normalize_text, _truetype_font

    avail_w = max(1, width - 2 * margin)
    avail_h = max(1, height - 2 * margin)
    if not paragraphs:
        return {
            "font": _truetype_font(min_size),
            "lines": [],
            "gap": 0,
            "font_size": min_size,
            "truncated": False,
            "margin": margin,
            "avail_w": avail_w,
            "avail_h": avail_h,
            "total_height": 0,
        }

    def build(size):
        font_obj = _truetype_font(size)
        normalize = _is_fallback_font(font_obj)
        items = []
        for para in paragraphs:
            para_text = _normalize_text(para) if normalize else para
            wrapped = [""] if para_text == "" else _wrap_text_line(draw, para_text, font_obj, avail_w)
            for text in wrapped:
                if text:
                    bbox = draw.textbbox((0, 0), text, font=font_obj)
                    left, top, right, bottom = bbox
                    item_w = max(1, right - left)
                    item_top = top
                    item_h = max(1, bottom - top)
                else:
                    left = top = 0
                    item_w = 0
                    item_top = 0
                    item_h = max(1, size // 2)
                items.append({
                    "text": text,
                    "left": left,
                    "top": item_top,
                    "width": item_w,
                    "height": item_h,
                })
        gap = max(1, size // 4)
        total = sum(item["height"] for item in items) + gap * max(0, len(items) - 1)
        return font_obj, items, gap, total

    start_size = max(min_size, min(max_size, height // 4))
    for size in range(start_size, min_size - 1, -1):
        font_obj, items, gap, total = build(size)
        if total <= avail_h:
            return {
                "font": font_obj,
                "lines": items,
                "gap": gap,
                "font_size": size,
                "truncated": False,
                "margin": margin,
                "avail_w": avail_w,
                "avail_h": avail_h,
                "total_height": total,
            }

    # Still too tall at the minimum readable size: clamp and ellipsize.
    size = min_size
    font_obj, items, gap, _total = build(size)
    selected = []
    used = 0
    for item in items:
        add = item["height"] + (gap if selected else 0)
        if used + add <= avail_h:
            selected.append(item)
            used += add
        else:
            break
    truncated = len(selected) < len(items)
    if not selected and items:
        selected = [items[0]]
        truncated = True
        used = selected[0]["height"]
    if truncated and selected:
        last = dict(selected[-1])
        last_text = _ellipsize_text(draw, last["text"], font_obj, avail_w)
        if last_text:
            bbox = draw.textbbox((0, 0), last_text, font=font_obj)
            left, top, right, bottom = bbox
            last.update({
                "text": last_text,
                "left": left,
                "top": top,
                "width": max(1, right - left),
                "height": max(1, bottom - top),
            })
        else:
            last.update({"text": "", "left": 0, "top": 0, "width": 0, "height": max(1, size // 2)})
        selected[-1] = last
        used = sum(item["height"] for item in selected) + gap * max(0, len(selected) - 1)
    return {
        "font": font_obj,
        "lines": selected,
        "gap": gap,
        "font_size": size,
        "truncated": truncated,
        "margin": margin,
        "avail_w": avail_w,
        "avail_h": avail_h,
        "total_height": used,
    }


def _capture_spectrum_bins():
    """Best-effort microphone FFT bins (0-255) for the visualizer tap.

    Returns ``None`` when audio capture or numpy is unavailable so the caller
    simply does not stream. No third-party audio library is required; if
    ``sounddevice`` is installed it is used opportunistically.
    """
    try:
        import numpy as np
        import sounddevice as sd
    except Exception:  # pragma: no cover - exercised when libs missing
        return None
    try:
        rate = 16000
        block = 512
        samples = sd.rec(block, samplerate=rate, channels=1, dtype="float32")
        sd.wait()
        mono = samples[:, 0]
        windowed = mono * np.hanning(len(mono))
        spectrum = np.abs(np.fft.rfft(windowed))
        # Aggregate the linear spectrum into log-spaced bands, normalise to 0-255.
        n = len(spectrum)
        bins = []
        for i in range(SPECTRUM_BINS):
            lo = int((n ** (i / SPECTRUM_BINS)))
            hi = int((n ** ((i + 1) / SPECTRUM_BINS)))
            if hi <= lo:
                hi = lo + 1
            band = float(np.max(spectrum[lo:hi])) if hi <= n else 0.0
            bins.append(band)
        peak = max(bins) or 1.0
        return [int(min(255, max(0, round(b / peak * 255)))) for b in bins]
    except Exception:  # pragma: no cover - mic/permission failures
        return None


def _hello_payload():
    try:
        from . import __version__
    except Exception:
        __version__ = "0.0.0"
    return {"type": "hello", "version": __version__, "capabilities": ["ota"]}


class Client:
    def __init__(self, display, spectrum_capture=None, spectrum_interval=None):
        self.display = display
        telemetry = get_telemetry()
        self._tracer = telemetry.get_tracer()
        meter = telemetry.get_meter()
        self._frames_rendered = meter.create_counter(
            "device.frames_rendered_total",
            unit="{frame}",
            description="Total number of frames rendered to the display",
        )
        self._connection_errors = meter.create_counter(
            "device.connection_errors_total",
            unit="{error}",
            description="Total number of WebSocket connection errors",
        )
        self._reconnects = meter.create_counter(
            "device.reconnects_total",
            unit="{reconnect}",
            description="Total number of WebSocket reconnects",
        )

        # Protocol v2 state. Defaults are v1: no welcome means no v2 features.
        self._protocol = 1
        self._capabilities = set()
        self._last_source = None
        self._ws = None
        self._inputs_cap = False
        self._input_hub = None

        # Audio spectrum tap (opt-in, off by default).
        self._spectrum_opt_in = config.spectrum_enabled()
        self._spectrum_capture = spectrum_capture or _capture_spectrum_bins
        self._spectrum_interval = (
            spectrum_interval if spectrum_interval is not None else 1.0 / SPECTRUM_HZ
        )
        self._spectrum_active = threading.Event()
        self._spectrum_stop = threading.Event()
        self._spectrum_thread = None
        self._spectrum_lock = threading.Lock()

        # OTA firmware polling (off render loop)
        self._ota_thread = None
        self._ota_stop = threading.Event()
        self._ota_lock = threading.Lock()

        # One-shot / deduplicated log state.
        self._size_mismatch_warned = False
        self._connection_lost_logged = False
        self._auth_error_logged = False

    # -- rendering -----------------------------------------------------------

    def render_image(self, b64):
        raw = base64.b64decode(b64)
        img = Image.open(io.BytesIO(raw)).convert("RGB")
        src_w, src_h = img.size
        if getattr(self.display, "native_size", False):
            # Preview with no explicit LEDIT_COLS/ROWS: preserve the received
            # frame's native pixel size (e.g. a 128x32 device stays 128x32).
            if (src_w, src_h) != (self.display.width, self.display.height) and not self._size_mismatch_warned:
                self._size_mismatch_warned = True
                log(
                    "info",
                    "preview following native frame size %dx%d "
                    "(LEDIT_COLS/LEDIT_ROWS not set)" % (src_w, src_h),
                )
        else:
            if (src_w, src_h) != (self.display.width, self.display.height) and not self._size_mismatch_warned:
                self._size_mismatch_warned = True
                log(
                    "warning",
                    "received %dx%d frame but display is %dx%d — set LEDIT_COLS=%d LEDIT_ROWS=%d "
                    "to match the server device size (frames will be scaled to fit)"
                    % (src_w, src_h, self.display.width, self.display.height, src_w, src_h),
                )
            img = img.resize((self.display.width, self.display.height), RESAMPLE)
        self.display.show(img)
        self._frames_rendered.add(1, {"frame.type": "image"})

    def render_text(self, title, message):
        img = Image.new("RGB", (self.display.width, self.display.height), (0, 0, 0))
        draw = ImageDraw.Draw(img)
        paragraphs = []
        if title:
            paragraphs.extend(str(title).splitlines() or [str(title)])
        if message:
            paragraphs.extend(str(message).splitlines())
        layout = _layout_text(draw, paragraphs, self.display.width, self.display.height)
        lines = layout["lines"]
        if lines:
            gap = layout["gap"]
            font_obj = layout["font"]
            margin = layout["margin"]
            avail_w = layout["avail_w"]
            avail_h = layout["avail_h"]
            total = layout["total_height"]
            y = margin + max(0, (avail_h - total) // 2)
            for item in lines:
                if item["text"]:
                    ink_left = margin + max(0, (avail_w - item["width"]) // 2)
                    draw_x = ink_left - item["left"]
                    draw_y = y - item["top"]
                    draw.text((draw_x, draw_y), item["text"], fill=(255, 255, 255), font=font_obj)
                y += item["height"] + gap
        self.display.show(img)
        self._frames_rendered.add(1, {"frame.type": "text"})

    # -- physical inputs -----------------------------------------------------

    def set_input_hub(self, hub):
        """Attach the local input hub wired to this client's transport."""
        self._input_hub = hub

    def send_input_json(self, payload):
        """Send an encoded input event; fall back to legacy actions on v1."""
        if self._inputs_cap:
            ws = self._ws
            if ws is None:
                return
            try:
                ws.send(payload)
            except Exception:  # noqa: BLE001 - disconnected socket is best-effort
                pass
            return
        try:
            data = json.loads(payload)
        except (ValueError, TypeError):
            return
        if not isinstance(data, dict):
            return
        src = data.get("source")
        ev = data.get("event")
        if src == "button:next" and ev in ("press", "hold"):
            action = "next" if ev == "press" else "hold"
        elif src == "button:pause" and ev in ("press", "hold"):
            action = "pause" if ev == "press" else "hold"
        else:
            return
        ws = self._ws
        if ws is None:
            return
        try:
            ws.send(json.dumps({"action": action}))
        except Exception:  # noqa: BLE001 - disconnected socket is best-effort
            pass

    # -- protocol v2 negotiation --------------------------------------------

    def _handle_welcome(self, data):
        """Enable v2 features only when the server advertises protocol >= 2."""
        caps = data.get("capabilities")
        proto = data.get("protocol", 0)
        if not isinstance(proto, int) or proto < 2:
            return
        if not isinstance(caps, list):
            return
        self._protocol = 2
        self._capabilities = {c for c in caps if isinstance(c, str)}
        self._inputs_cap = "inputs" in self._capabilities
        if self._input_hub is not None:
            self._input_hub.set_active(self._inputs_cap)
        log("info", "server protocol v2: capabilities=%s" % sorted(self._capabilities))
        self._maybe_start_ota()

    def _maybe_start_ota(self):
        # OTA gated on server capability and interval > 0
        if "ota" not in self._capabilities and "firmware" not in self._capabilities:
            return
        interval = config.update_interval()
        if interval == 0:
            return
        self._ensure_ota_thread()

    def _ensure_ota_thread(self):
        with self._ota_lock:
            if self._ota_thread is not None and self._ota_thread.is_alive():
                return
            self._ota_stop.clear()
            self._ota_thread = threading.Thread(target=self._ota_loop, name="ledit-ota", daemon=True)
            self._ota_thread.start()

    def _ota_loop(self):
        # Import lazily to avoid cost when OTA disabled
        try:
            from . import firmware as _fw
            from . import __version__ as _ver
        except Exception:
            return
        # current version
        try:
            from . import __version__
            cur = __version__
        except Exception:
            cur = "0.0.0"
        while not self._ota_stop.is_set():
            try:
                tok = config.token_optional()
                if tok:
                    srv = config.server_url()
                    ch = config.update_channel() or None
                    _fw.check_and_update(srv, tok, cur, channel=ch)
            except Exception:
                log("warning", "ota poll failed")
            interval = config.update_interval()
            if interval == 0:
                return
            # sleep with stop check
            self._ota_stop.wait(timeout=interval)

    def on_open(self, ws):
        self._ws = ws
        self._connection_lost_logged = False
        self._auth_error_logged = False
        try:
            ws.send(json.dumps(_hello_payload()))
        except Exception:
            pass

    def _track_source(self, data):
        src = data.get("source")
        if isinstance(src, str):
            self._last_source = src

    def _apply_brightness(self, data):
        """Apply a live brightness hint, ignoring absent/out-of-range/invalid."""
        if "brightness" not in self._capabilities:
            return
        level = data.get("brightness")
        if isinstance(level, bool) or not isinstance(level, int):
            return
        if level < 0 or level > 100:
            return
        try:
            self.display.set_brightness(level)
        except Exception:  # noqa: BLE001 - display must never take the feed down
            log("warning", "failed to apply brightness hint")

    # -- spectrum tap --------------------------------------------------------

    def _update_spectrum_gate(self):
        active = (
            self._spectrum_opt_in
            and self._protocol >= 2
            and "spectrum" in self._capabilities
            and self._last_source in VISUALIZER_SOURCES
        )
        if active:
            self._spectrum_active.set()
            self._ensure_spectrum_thread()
        else:
            self._spectrum_active.clear()

    def _ensure_spectrum_thread(self):
        with self._spectrum_lock:
            if self._spectrum_thread is not None and self._spectrum_thread.is_alive():
                return
            self._spectrum_stop.clear()
            self._spectrum_thread = threading.Thread(
                target=self._spectrum_loop, name="ledit-spectrum", daemon=True
            )
            self._spectrum_thread.start()

    def _spectrum_loop(self):
        while not self._spectrum_stop.is_set():
            if self._spectrum_active.is_set():
                bins = self._capture_bins()
                if bins:
                    self._send_spectrum(bins)
            time.sleep(self._spectrum_interval)

    def _capture_bins(self):
        if not self._spectrum_opt_in:
            return None
        try:
            return self._spectrum_capture()
        except Exception:  # noqa: BLE001 - capture failure must not crash
            return None

    def _send_spectrum(self, bins):
        ws = self._ws
        if ws is None:
            return
        try:
            ws.send(json.dumps({"type": "spectrum", "bins": list(bins)}))
        except Exception:  # noqa: BLE001 - disconnected socket is best-effort
            pass

    def close(self):
        """Stop the spectrum thread (called on shutdown)."""
        self._spectrum_active.clear()
        self._spectrum_stop.set()
        self._ota_stop.set()
        thread = self._spectrum_thread
        if thread is not None and thread.is_alive():
            thread.join(timeout=0.2)
        ota = self._ota_thread
        if ota is not None and ota.is_alive():
            ota.join(timeout=0.2)
        hub = self._input_hub
        if hub is not None:
            try:
                hub.close()
            except Exception:  # noqa: BLE001 - best-effort shutdown
                pass

    # -- websocket callbacks -------------------------------------------------

    def on_message(self, _ws, message):
        if _ws is not None:
            self._ws = _ws
        with self._tracer.start_as_current_span("device.message.received"):
            try:
                data = json.loads(message)
            except (ValueError, TypeError):
                log("warning", "received invalid JSON frame")
                return
            if isinstance(data, dict) and data.get("type") == "welcome":
                self._handle_welcome(data)
                return
            self._apply_brightness(data)
            self._track_source(data)
            self._update_spectrum_gate()
            if "image" in data:
                with self._tracer.start_as_current_span("device.render.image"):
                    self.render_image(data["image"])
            else:
                with self._tracer.start_as_current_span("device.render.text"):
                    self.render_text(data.get("title", ""), data.get("message", ""))

    def _note_reconnecting(self):
        if not self._connection_lost_logged:
            self._connection_lost_logged = True
            log("warning", "connection lost — reconnecting automatically")

    def on_error(self, _ws, error):
        self._connection_errors.add(1)
        detail = str(error)
        with self._tracer.start_as_current_span("device.connection.error") as span:
            span.set_attribute("error.type", detail)
            span.record_exception(Exception(error))
            span.set_status("ERROR", detail)
        lowered = detail.lower()
        if "401" in lowered or "403" in lowered or "unauthorized" in lowered or "forbidden" in lowered:
            if not self._auth_error_logged:
                self._auth_error_logged = True
                log(
                    "error",
                    "device token rejected (401/403) — create a new token in Admin → Devices, "
                    "or enroll this device in Admin → Discovery",
                )
            log("debug", "handshake detail: %s" % detail)
            return
        self._note_reconnecting()
        log("debug", "connection error: %s" % detail)

    def on_close(self, _ws, *_args):
        self._note_reconnecting()

    def on_reconnect(self, *_args):
        self._reconnects.add(1)
        self._connection_lost_logged = False
        self._auth_error_logged = False
        log("info", "reconnected")
