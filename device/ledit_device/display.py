"""Display surfaces: a hardware RGB matrix or a file-based preview."""

import os
import sys
import threading
import time
import unicodedata

from .config import env_int, log

try:
    from PIL import Image, ImageDraw, ImageFont
except ImportError:  # pragma: no cover
    sys.stderr.write("Pillow is required: pip install pillow\n")
    raise


_BUNDLED_FONT_DIR = os.path.join(os.path.dirname(__file__), "fonts")

# System TTF candidates, checked in order after an explicit LEDIT_FONT_PATH
# override. Minimal Pi images often have none of these, so keep normalization
# and the Pillow bitmap fallback reliable.
_SYSTEM_FONT_CANDIDATES = [
    os.path.join(_BUNDLED_FONT_DIR, "PixelifySans.ttf"),
    "/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf",
    "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
    "/usr/share/fonts/truetype/liberation/LiberationSans-Regular.ttf",
    "/usr/share/fonts/truetype/liberation/LiberationMono-Regular.ttf",
    "/usr/share/fonts/truetype/noto/NotoSans-Regular.ttf",
    "/usr/share/fonts/truetype/noto/NotoSansMono-Regular.ttf",
    "/usr/share/fonts/noto/NotoSans-Regular.ttf",
    "/usr/share/fonts/truetype/freefont/FreeSans.ttf",
]

# Punctuation transliteration for the Pillow bitmap fallback, which only has
# a tiny ASCII-like glyph set. Values must be plain text that the bitmap font
# can draw (no tofu boxes for em dashes, curly quotes, etc.).
_PUNCTUATION_FALLBACK = str.maketrans({
    "\u2014": "-",   # em dash
    "\u2013": "-",   # en dash
    "\u2012": "-",   # figure dash
    "\u2015": "-",   # horizontal bar
    "\u2212": "-",   # minus sign
    "\u2010": "-",   # hyphen
    "\u2011": "-",   # non-breaking hyphen
    "\u2018": "'",   # left single quote
    "\u2019": "'",   # right single quote
    "\u201a": "'",   # single low quote
    "\u201b": "'",   # single high-reversed quote
    "\u201c": '"',   # left double quote
    "\u201d": '"',   # right double quote
    "\u201e": '"',   # double low quote
    "\u201f": '"',   # double high-reversed quote
    "\u00ab": '"',   # left guillemet
    "\u00bb": '"',   # right guillemet
    "\u2026": "...", # ellipsis
    "\u2022": "-",   # bullet
    "\u00b7": "-",   # middle dot
    "\u25cf": "-",   # black circle
    "\u25aa": "-",   # small black square
    "\u2192": "->",  # right arrow
    "\u2190": "<-",  # left arrow
    "\u2194": "<->", # left-right arrow
    "\u00d7": "x",   # multiplication sign
    "\u00f7": "/",   # division sign
    "\u2122": "TM",  # trade mark
    "\u00a9": "(c)", # copyright
    "\u00ae": "(R)", # registered
    "\u2713": "v",   # check mark
    "\u2714": "v",
    "\u2717": "x",   # ballot x
    "\u2718": "x",
    "\u00a0": " ",   # non-breaking space
    "\u2007": " ",
    "\u202f": " ",
    "\u2009": " ",
    "\u200a": " ",
    "\u200b": "",    # zero-width space
    "\ufeff": "",    # BOM
})

_override_warned = False


def _normalize_text(text):
    """Transliterate Unicode punctuation/accents for bitmap fallback fonts."""
    if not text:
        return ""
    value = str(text).translate(_PUNCTUATION_FALLBACK)
    decomposed = unicodedata.normalize("NFKD", value)
    return "".join(ch for ch in decomposed if not unicodedata.combining(ch))


def _is_fallback_font(font_obj):
    return bool(getattr(font_obj, "_ledit_fallback", False))


def _load_truetype(path, size):
    try:
        font = ImageFont.truetype(path, size)
        font._ledit_fallback = False
        return font
    except Exception:  # noqa: BLE001 - unreadable/invalid font falls through
        return None


def _truetype_font(size):
    """Resolve a font: LEDIT_FONT_PATH, bundled/system TTF, bitmap fallback."""
    global _override_warned
    override = os.getenv("LEDIT_FONT_PATH", "").strip()
    if override:
        if os.path.exists(override):
            font = _load_truetype(override, size)
            if font is not None:
                return font
        if not _override_warned:
            _override_warned = True
            log(
                "warning",
                "LEDIT_FONT_PATH=%s could not be loaded; falling back to system fonts"
                % override,
            )
    for path in _SYSTEM_FONT_CANDIDATES:
        if os.path.exists(path):
            font = _load_truetype(path, size)
            if font is not None:
                return font
    font = ImageFont.load_default()
    font._ledit_fallback = True
    return font


class Display:
    """Abstraction over the output surface (hardware matrix or file preview)."""

    @property
    def width(self):  # pragma: no cover
        raise NotImplementedError  # pragma: no cover

    @property
    def height(self):  # pragma: no cover
        raise NotImplementedError  # pragma: no cover

    def show(self, image):  # pragma: no cover
        raise NotImplementedError  # pragma: no cover

    def set_brightness(self, level):  # pragma: no cover
        """Apply a live brightness hint (0-100). No-op on file/preview surfaces.

        Overridden by :class:`MatrixDisplay`; out-of-range values are ignored by
        the hardware implementation.
        """
        return


class MatrixDisplay(Display):  # pragma: no cover - hardware
    def __init__(self):  # pragma: no cover
        from rgbmatrix import RGBMatrix, RGBMatrixOptions  # deferred import  # pragma: no cover

        options = RGBMatrixOptions()  # pragma: no cover
        options.rows = env_int("LEDIT_ROWS", 64)  # pragma: no cover
        options.cols = env_int("LEDIT_COLS", 64)  # pragma: no cover
        options.chain_length = env_int("LEDIT_CHAIN", 1)  # pragma: no cover
        options.parallel = env_int("LEDIT_PARALLEL", 1)  # pragma: no cover
        options.hardware_mapping = os.getenv("LEDIT_HARDWARE_MAPPING", "regular")  # pragma: no cover
        options.brightness = env_int("LEDIT_BRIGHTNESS", 80)  # pragma: no cover
        options.gpio_slowdown = env_int("LEDIT_GPIO_SLOWDOWN", 1)  # pragma: no cover
        options.pwm_bits = 11  # pragma: no cover
        self.matrix = RGBMatrix(options=options)  # pragma: no cover
        self._brightness_lock = threading.Lock()  # pragma: no cover

    @property
    def width(self):  # pragma: no cover
        return self.matrix.width  # pragma: no cover

    @property
    def height(self):  # pragma: no cover
        return self.matrix.height  # pragma: no cover

    def show(self, image):  # pragma: no cover
        canvas = self.matrix.CreateFrameCanvas()  # pragma: no cover
        canvas.SetImage(image)  # pragma: no cover
        self.matrix.SwapOnVSync(canvas)  # pragma: no cover

    def set_brightness(self, level):
        """Update the hardware PWM brightness live, without recreating matrix.

        Ignores non-integer and out-of-range values; a no-op when the driver
        does not expose a writable ``brightness`` attribute.
        """
        if isinstance(level, bool) or not isinstance(level, int):
            return
        if level < 0 or level > 100:
            return
        lock = getattr(self, "_brightness_lock", None)
        if lock is None:
            return
        with lock:
            matrix = getattr(self, "matrix", None)
            if matrix is None or not hasattr(matrix, "brightness"):
                return
            try:
                matrix.brightness = level
            except Exception:  # noqa: BLE001 - driver may reject; best effort
                pass


class FileDisplay(Display):
    """Writes each frame as a PNG file; for testing without hardware."""

    DEFAULT_MAX_FRAMES = 500
    FIRST_LOGS = 3
    SUMMARY_EVERY_FRAMES = 100
    SUMMARY_INTERVAL_SECONDS = 5.0

    def __init__(self, outdir, width, height, max_frames=None, native_size=False):
        os.makedirs(outdir, exist_ok=True)
        self.outdir = outdir
        self._width = width
        self._height = height
        # When no explicit matrix dimensions were configured, preview frames
        # keep the received frame's native size instead of being squashed into
        # the 64x64 default logical size.
        self.native_size = bool(native_size)
        self.counter = 0
        if max_frames is None:
            max_frames = env_int("LEDIT_PREVIEW_MAX_FRAMES", self.DEFAULT_MAX_FRAMES)
        self.max_frames = max(0, max_frames)
        self._cap_logged = False
        self._last_summary_time = time.monotonic()

    @property
    def width(self):
        return self._width

    @property
    def height(self):
        return self._height

    def show(self, image):
        if self.native_size:
            self._width, self._height = image.size
        self.counter += 1
        path = None
        if self.max_frames == 0 or self.counter <= self.max_frames:
            path = os.path.join(self.outdir, "frame_%06d.png" % self.counter)
            image.save(path)
        elif not self._cap_logged:
            self._cap_logged = True
            log(
                "warning",
                "preview frame file cap reached (%d); not writing further frame_*.png files "
                "(set LEDIT_PREVIEW_MAX_FRAMES=0 for unlimited; latest.png is still updated)"
                % self.max_frames,
            )

        latest_path = os.path.join(self.outdir, "latest.png")
        image.save(latest_path)

        if self.counter <= self.FIRST_LOGS:
            if path:
                log("info", "saved frame %s (latest.png updated)" % path)
            else:
                log("info", "saved latest.png")
            return

        now = time.monotonic()
        periodic = self.SUMMARY_EVERY_FRAMES > 0 and self.counter % self.SUMMARY_EVERY_FRAMES == 0
        elapsed = now - self._last_summary_time >= self.SUMMARY_INTERVAL_SECONDS
        if periodic or elapsed:
            self._last_summary_time = now
            written = self.counter if self.max_frames == 0 else min(self.counter, self.max_frames)
            log(
                "info",
                "preview: %d frames received (%d frame files, latest.png updated)"
                % (self.counter, written),
            )


def _explicit_dimension(name):
    value = os.getenv(name)
    return value is not None and value.strip() != ""


def _preview_display(outdir):
    cols = env_int("LEDIT_COLS", 64)
    rows = env_int("LEDIT_ROWS", 64)
    native = not (_explicit_dimension("LEDIT_COLS") or _explicit_dimension("LEDIT_ROWS"))
    return FileDisplay(outdir, cols, rows, native_size=native)


def make_display():
    preview = os.getenv("LEDIT_PREVIEW_DIR")
    if preview:
        return _preview_display(preview)
    try:
        return MatrixDisplay()
    except ImportError:
        fallback_dir = "/tmp/ledit_frames"
        log(
            "warning",
            "rpi-rgb-led-matrix not installed; writing preview frames to %s "
            "(set LEDIT_PREVIEW_DIR to choose another directory)" % fallback_dir,
        )
        return _preview_display(fallback_dir)
