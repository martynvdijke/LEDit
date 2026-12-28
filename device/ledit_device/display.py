"""Display surfaces: a hardware RGB matrix or a file-based preview."""

import os
import sys
import threading
import time

from .config import env_int, log

try:
    from PIL import Image, ImageDraw, ImageFont
except ImportError:  # pragma: no cover
    sys.stderr.write("Pillow is required: pip install pillow\n")
    raise


def _truetype_font(size):
    candidates = [
        "/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf",
        "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
    ]
    for path in candidates:
        if os.path.exists(path):
            return ImageFont.truetype(path, size)
    return ImageFont.load_default()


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

    def __init__(self, outdir, width, height, max_frames=None):
        os.makedirs(outdir, exist_ok=True)
        self.outdir = outdir
        self._width = width
        self._height = height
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


def make_display():
    preview = os.getenv("LEDIT_PREVIEW_DIR")
    if preview:
        return FileDisplay(preview, env_int("LEDIT_COLS", 64), env_int("LEDIT_ROWS", 64))
    try:
        return MatrixDisplay()
    except ImportError:
        fallback_dir = "/tmp/ledit_frames"
        log(
            "warning",
            "rpi-rgb-led-matrix not installed; writing preview frames to %s "
            "(set LEDIT_PREVIEW_DIR to choose another directory)" % fallback_dir,
        )
        return FileDisplay(fallback_dir, env_int("LEDIT_COLS", 64), env_int("LEDIT_ROWS", 64))
