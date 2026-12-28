"""Regression tests for the Raspberry Pi / device audit fixes."""

import logging
from types import SimpleNamespace

import pytest
from PIL import Image, ImageDraw

from ledit_device import __version__, config
from ledit_device.client import Client, _layout_text, redact_token, redact_url
from ledit_device.display import FileDisplay


def _text_bbox(path):
    img = Image.open(path).convert("L")
    return img, img.getbbox()


def test_render_text_fits_and_wraps_64x64(tmp_path):
    display = FileDisplay(str(tmp_path), 64, 64)
    client = Client(display)
    client.render_text("", "Dinner is ready — come to the kitchen now")
    img, bbox = _text_bbox(tmp_path / "frame_000001.png")
    assert bbox is not None
    assert bbox[0] >= 1 and bbox[1] >= 1
    assert bbox[2] <= 63 and bbox[3] <= 63
    assert img.size == (64, 64)

    draw = ImageDraw.Draw(Image.new("RGB", (64, 64)))
    layout = _layout_text(draw, ["Dinner is ready — come to the kitchen now"], 64, 64)
    assert len(layout["lines"]) > 1
    assert all(item["width"] <= layout["avail_w"] for item in layout["lines"])


def test_render_text_fits_and_wraps_128x32(tmp_path):
    display = FileDisplay(str(tmp_path), 128, 32)
    client = Client(display)
    client.render_text("", "Dinner is ready — come to the kitchen now")
    img, bbox = _text_bbox(tmp_path / "frame_000001.png")
    assert bbox is not None
    assert bbox[0] >= 1 and bbox[1] >= 1
    assert bbox[2] <= 127 and bbox[3] <= 31
    assert img.size == (128, 32)

    draw = ImageDraw.Draw(Image.new("RGB", (128, 32)))
    layout = _layout_text(draw, ["Dinner is ready — come to the kitchen now"], 128, 32)
    assert len(layout["lines"]) > 1
    assert all(item["width"] <= layout["avail_w"] for item in layout["lines"])


def test_render_text_multiline_title_ellipsizes_when_too_tall(tmp_path):
    display = FileDisplay(str(tmp_path), 128, 32)
    client = Client(display)
    title = "This is a fairly long notification title"
    message = "line one\nline two\nline three\nline four\nline five\nline six"
    client.render_text(title, message)
    img, bbox = _text_bbox(tmp_path / "frame_000001.png")
    assert bbox is not None
    assert bbox[0] >= 1 and bbox[1] >= 1
    assert bbox[2] <= 127 and bbox[3] <= 31

    draw = ImageDraw.Draw(Image.new("RGB", (128, 32)))
    paragraphs = [title] + message.splitlines()
    layout = _layout_text(draw, paragraphs, 128, 32)
    assert layout["truncated"] is True
    assert layout["lines"][-1]["text"].endswith("...")


def test_render_text_handles_long_unbroken_word(tmp_path):
    display = FileDisplay(str(tmp_path), 64, 64)
    client = Client(display)
    client.render_text("Title", "Supercalifragilisticexpialidocious")
    _img, bbox = _text_bbox(tmp_path / "frame_000001.png")
    assert bbox is not None
    assert bbox[0] >= 1 and bbox[1] >= 1
    assert bbox[2] <= 63 and bbox[3] <= 63


class FakeTelemetry:
    def __init__(self):
        self.shutdown_calls = 0

    def shutdown(self):
        self.shutdown_calls += 1


def test_cli_help_exits_without_telemetry(monkeypatch, capsys):
    from ledit_device import __main__ as main_mod

    calls = {"telemetry": 0, "provision": 0}

    def fake_init():
        calls["telemetry"] += 1
        return FakeTelemetry()

    monkeypatch.setattr(main_mod, "init_telemetry", fake_init)
    monkeypatch.setattr("ledit_device.discovery.start_advertising", lambda *a, **k: calls.__setitem__("provision", 1))
    with pytest.raises(SystemExit) as exc:
        main_mod.main(["--help"])
    assert exc.value.code == 0
    out = capsys.readouterr().out
    assert "--check-config" in out
    assert "--version" in out
    assert calls["telemetry"] == 0
    assert calls["provision"] == 0


def test_cli_version_exits_without_telemetry(monkeypatch, capsys):
    from ledit_device import __main__ as main_mod

    monkeypatch.setattr(main_mod, "init_telemetry", lambda: pytest.fail("telemetry initialized"))
    with pytest.raises(SystemExit) as exc:
        main_mod.main(["--version"])
    assert exc.value.code == 0
    assert __version__ in capsys.readouterr().out


def test_cli_check_config_masks_token_and_resolves(monkeypatch, capsys, tmp_path):
    from ledit_device import __main__ as main_mod

    monkeypatch.setenv("LEDIT_CONFIG_DIR", str(tmp_path))
    monkeypatch.setenv("LEDIT_SERVER", "ws://example:8080/")
    monkeypatch.setenv("LEDIT_TOKEN", "super-secret-token")
    monkeypatch.setenv("LEDIT_COLS", "128")
    monkeypatch.setenv("LEDIT_ROWS", "32")
    monkeypatch.setenv("LEDIT_PREVIEW_DIR", str(tmp_path / "frames"))
    monkeypatch.setattr(main_mod, "init_telemetry", lambda: pytest.fail("telemetry initialized"))

    main_mod.main(["--check-config"])
    out = capsys.readouterr().out
    assert "server: ws://example:8080" in out
    assert "super-secret-token" not in out
    assert "<redacted>" in out
    assert "128x32" in out
    assert str(tmp_path / "frames") in out

    main_mod.main([
        "--check-config",
        "--server", "ws://cli:1234",
        "--cols", "64",
        "--rows", "64",
        "--preview-dir", "/tmp/cli_preview",
        "--token", "other-secret",
    ])
    out2 = capsys.readouterr().out
    assert "server: ws://cli:1234" in out2
    assert "64x64" in out2
    assert "/tmp/cli_preview" in out2
    assert "other-secret" not in out2


def test_cli_overrides_env_and_redacts_startup_log(monkeypatch, tmp_path, caplog):
    from unittest import mock
    from ledit_device import __main__ as main_mod

    monkeypatch.setenv("LEDIT_SERVER", "ws://old:1111")
    monkeypatch.setenv("LEDIT_TOKEN", "old-token")
    mock_ws_instance = mock.MagicMock()
    mock_ws_cls = mock.MagicMock(return_value=mock_ws_instance)
    mock_display = mock.MagicMock(width=32, height=16)
    mock_telemetry = FakeTelemetry()
    with mock.patch.object(main_mod.websocket, "WebSocketApp", mock_ws_cls), \
         mock.patch.object(main_mod, "make_display", return_value=mock_display) as disp, \
         mock.patch.object(main_mod, "Client", return_value=mock.MagicMock()), \
         mock.patch.object(main_mod, "init_telemetry", return_value=mock_telemetry):
        with caplog.at_level(logging.INFO, logger="ledit_device"):
            main_mod.main([
                "--server", "ws://new:9999",
                "--token", "new-secret-token",
                "--cols", "32",
                "--rows", "16",
                "--preview-dir", str(tmp_path),
            ])
    args, _kwargs = mock_ws_cls.call_args
    assert args[0] == "ws://new:9999/ws/device/new-secret-token?protocol=2"
    assert disp.called
    assert "new-secret-token" not in caplog.text
    assert "<redacted>" in caplog.text
    assert mock_telemetry.shutdown_calls == 1


def test_main_provisioning_logs_start_and_timeout(monkeypatch, tmp_path, caplog):
    from unittest import mock
    from ledit_device import __main__ as main_mod

    monkeypatch.delenv("LEDIT_TOKEN", raising=False)
    monkeypatch.setenv("LEDIT_CONFIG_DIR", str(tmp_path))
    monkeypatch.setenv("LEDIT_SERVER", "ws://example:8080")
    seen = {}

    def fake_provision(server, fp, nonce, interval=2.0, timeout=300, progress_interval=15.0):
        seen["timeout"] = timeout
        return None

    with mock.patch.object(main_mod, "init_telemetry", return_value=FakeTelemetry()), \
         mock.patch.object(main_mod, "make_display"), \
         mock.patch("ledit_device.discovery.start_advertising", return_value=None), \
         mock.patch("ledit_device.discovery.provision", side_effect=fake_provision), \
         mock.patch.object(main_mod, "token", side_effect=SystemExit(1)):
        with caplog.at_level(logging.INFO, logger="ledit_device"):
            with pytest.raises(SystemExit):
                main_mod.main(["--provision-timeout", "1"])

    assert seen["timeout"] == 1
    assert "waiting for enrollment in Admin → Discovery (Ctrl-C to cancel)" in caplog.text
    assert "fingerprint=" in caplog.text
    assert "ws://example:8080" in caplog.text
    assert "provisioning timed out after 1" in caplog.text


def test_provision_periodic_status_and_timeout(monkeypatch, caplog):
    import ledit_device.discovery as disc

    clock = {"t": 0.0}

    def fake_time():
        return clock["t"]

    def fake_sleep(seconds):
        clock["t"] += seconds

    fake_time_mod = SimpleNamespace(time=fake_time, sleep=fake_sleep)
    monkeypatch.setattr(disc, "time", fake_time_mod)

    def fake_urlopen(url, timeout=5):
        raise OSError("offline")

    monkeypatch.setattr(disc.urllib.request, "urlopen", fake_urlopen)
    with caplog.at_level(logging.INFO, logger="ledit_device"):
        tok = disc.provision("ws://example:8080", "fp", "nonce", interval=2.0, timeout=32.0, progress_interval=15.0)
    assert tok is None
    assert "still waiting for enrollment in Admin → Discovery" in caplog.text
    assert "elapsed" in caplog.text
    assert "polls" in caplog.text


def test_redact_helpers_never_return_raw_token():
    assert "secret" not in redact_token("secret")
    assert redact_token("secret") == "<redacted>"
    assert redact_token(None) == "(none)"
    url = redact_url("ws://example:8080/", "secret-token")
    assert "secret-token" not in url
    assert "<redacted>" in url
    assert url == "ws://example:8080/ws/device/<redacted>?protocol=2"


def test_token_legacy_file_fallback_and_preferred_device_token(tmp_path, monkeypatch):
    monkeypatch.delenv("LEDIT_TOKEN", raising=False)
    monkeypatch.setenv("LEDIT_CONFIG_DIR", str(tmp_path))
    (tmp_path / "token").write_text("legacy-token\n")
    assert config.token_optional() == "legacy-token"
    assert config.token() == "legacy-token"
    (tmp_path / "device_token").write_text("preferred-token\n")
    assert config.token_optional() == "preferred-token"
    assert config.token() == "preferred-token"


def test_preview_frame_cap_latest_png_and_log_throttle(tmp_path, monkeypatch, caplog):
    monkeypatch.setenv("LEDIT_PREVIEW_MAX_FRAMES", "3")
    fd = FileDisplay(str(tmp_path), 8, 8)
    img = Image.new("RGB", (8, 8), "red")
    with caplog.at_level(logging.INFO, logger="ledit_device"):
        for _ in range(10):
            fd.show(img)
    frames = sorted(p.name for p in tmp_path.glob("frame_*.png"))
    assert frames == ["frame_000001.png", "frame_000002.png", "frame_000003.png"]
    assert (tmp_path / "latest.png").exists()
    assert Image.open(tmp_path / "latest.png").size == (8, 8)
    assert fd.counter == 10
    info_lines = [r for r in caplog.records if r.levelno == logging.INFO]
    assert len(info_lines) < 10
    assert "preview frame file cap reached" in caplog.text


def test_preview_max_frames_zero_unlimited(tmp_path, monkeypatch):
    monkeypatch.setenv("LEDIT_PREVIEW_MAX_FRAMES", "0")
    fd = FileDisplay(str(tmp_path), 8, 8)
    img = Image.new("RGB", (8, 8), "blue")
    for _ in range(5):
        fd.show(img)
    assert len(list(tmp_path.glob("frame_*.png"))) == 5


def test_make_display_fallback_warning_names_dir_and_env(monkeypatch, caplog):
    from unittest import mock
    from ledit_device.display import make_display

    monkeypatch.delenv("LEDIT_PREVIEW_DIR", raising=False)
    with mock.patch("ledit_device.display.MatrixDisplay", side_effect=ImportError("no hw")):
        with caplog.at_level(logging.WARNING, logger="ledit_device"):
            disp = make_display()
    assert isinstance(disp, FileDisplay)
    assert disp.outdir == "/tmp/ledit_frames"
    assert "/tmp/ledit_frames" in caplog.text
    assert "LEDIT_PREVIEW_DIR" in caplog.text


def _capture_formatted_logs(caplog):
    import io
    from ledit_device import config as config_mod

    stream = io.StringIO()

    class _ListHandler(logging.Handler):
        def emit(self, record):
            stream.write(self.format(record) + "\n")

    handler = _ListHandler()
    handler.setFormatter(config_mod._LOG_FORMATTER)
    config_mod._logger.addHandler(handler)
    return handler, stream


def test_console_logs_have_severity_and_component_prefixes(tmp_path):
    from ledit_device.display import make_display
    from unittest import mock

    display = FileDisplay(str(tmp_path), 32, 32)
    client = Client(display)
    handler, stream = _capture_formatted_logs(None)
    from ledit_device import config as config_mod

    try:
        client.on_reconnect(None)
        client.on_error(None, "boom")
        client.on_error(None, "Handshake status 401 Unauthorized")
        with mock.patch.dict("os.environ", {"LEDIT_PREVIEW_DIR": str(tmp_path)}):
            preview = make_display()
            preview.show(Image.new("RGB", (32, 32), "red"))
    finally:
        config_mod._logger.removeHandler(handler)
    lines = stream.getvalue().splitlines()
    assert any(
        line.startswith("[") and " INFO  [client] reconnected" in line for line in lines
    ), lines
    assert any(" WARN  [client] connection lost" in line for line in lines), lines
    assert any(" ERROR [client] device token rejected" in line for line in lines), lines
    assert any(" INFO  [display] saved frame" in line for line in lines), lines


def test_normalize_text_transliterates_punctuation_and_accents():
    from ledit_device.display import _normalize_text

    raw = "Dinner \u2014 \u201cready\u201d\u2026 caf\u00e9 \u2022 na\u00efve"
    normalized = _normalize_text(raw)
    assert normalized == 'Dinner - "ready"... cafe - naive'
    assert _normalize_text("A\u2013B \u2192 C") == "A-B -> C"


def test_unicode_fallback_em_dash_renders_like_hyphen(tmp_path, monkeypatch):
    from ledit_device.client import _layout_text

    monkeypatch.delenv("LEDIT_FONT_PATH", raising=False)
    monkeypatch.setattr("os.path.exists", lambda path: False)

    em_dash_dir = tmp_path / "em"
    hyphen_dir = tmp_path / "hy"
    Client(FileDisplay(str(em_dash_dir), 128, 32)).render_text("", "Dinner is ready \u2014 come now")
    Client(FileDisplay(str(hyphen_dir), 128, 32)).render_text("", "Dinner is ready - come now")

    em_img = Image.open(em_dash_dir / "frame_000001.png")
    hy_img = Image.open(hyphen_dir / "frame_000001.png")
    assert em_img.size == (128, 32)
    # Fallback must draw a visible dash, not a tofu box: identical pixels to '-'.
    assert em_img.tobytes() == hy_img.tobytes()
    assert em_img.convert("L").getbbox() is not None

    draw = ImageDraw.Draw(Image.new("RGB", (128, 32)))
    layout = _layout_text(draw, ["Dinner \u2014 ready"], 128, 32)
    assert layout["lines"]
    assert all("\u2014" not in item["text"] for item in layout["lines"])
    assert any("-" in item["text"] for item in layout["lines"])
    from ledit_device.display import _is_fallback_font

    assert _is_fallback_font(layout["font"]) is True


def test_font_override_preferred_over_system_fonts(tmp_path, monkeypatch):
    from unittest import mock
    from ledit_device import display as display_mod

    override = str(tmp_path / "custom.ttf")
    (tmp_path / "custom.ttf").write_bytes(b"fake")
    monkeypatch.setenv("LEDIT_FONT_PATH", override)
    monkeypatch.setattr(display_mod.os.path, "exists", lambda path: True)
    with mock.patch.object(display_mod.ImageFont, "truetype") as mock_tt:
        mock_tt.return_value = mock.MagicMock()
        font = display_mod._truetype_font(12)
    mock_tt.assert_called_once_with(override, 12)
    assert font == mock_tt.return_value
    assert getattr(font, "_ledit_fallback", False) is False


def test_font_invalid_override_falls_back_with_warning(tmp_path, monkeypatch, caplog):
    from unittest import mock
    from ledit_device import display as display_mod

    monkeypatch.setenv("LEDIT_FONT_PATH", str(tmp_path / "missing.ttf"))
    monkeypatch.setattr(display_mod.os.path, "exists", lambda path: False)
    monkeypatch.setattr(display_mod, "_override_warned", False)
    with caplog.at_level(logging.WARNING, logger="ledit_device"):
        font = display_mod._truetype_font(12)
    assert getattr(font, "_ledit_fallback", False) is True
    assert "LEDIT_FONT_PATH" in caplog.text


def test_preview_without_dims_preserves_native_frame_size(tmp_path, monkeypatch, caplog):
    from unittest import mock
    from ledit_device import display as display_mod

    for key in ("LEDIT_COLS", "LEDIT_ROWS", "LEDIT_FONT_PATH"):
        monkeypatch.delenv(key, raising=False)
    monkeypatch.setenv("LEDIT_PREVIEW_DIR", str(tmp_path))
    disp = display_mod.make_display()
    assert isinstance(disp, FileDisplay)
    assert disp.native_size is True
    assert (disp.width, disp.height) == (64, 64)

    import base64
    import io

    img = Image.new("RGB", (128, 32), "blue")
    buf = io.BytesIO()
    img.save(buf, format="PNG")
    b64 = base64.b64encode(buf.getvalue()).decode("ascii")
    client = Client(disp)
    with caplog.at_level(logging.INFO, logger="ledit_device"):
        client.render_image(b64)
    saved = Image.open(tmp_path / "frame_000001.png")
    assert saved.size == (128, 32)
    assert Image.open(tmp_path / "latest.png").size == (128, 32)
    assert "received 128x32 frame but display is 64x64" not in caplog.text
    assert "native frame size 128x32" in caplog.text
    assert (disp.width, disp.height) == (128, 32)

    # Subsequent text frames use the updated logical size.
    client.render_text("", "Hi \u2014 there")
    text_img = Image.open(tmp_path / "frame_000002.png")
    assert text_img.size == (128, 32)


def test_preview_with_explicit_dims_keeps_resize_behavior(tmp_path, monkeypatch, caplog):
    from ledit_device import display as display_mod

    monkeypatch.setenv("LEDIT_PREVIEW_DIR", str(tmp_path))
    monkeypatch.setenv("LEDIT_COLS", "64")
    monkeypatch.setenv("LEDIT_ROWS", "64")
    disp = display_mod.make_display()
    assert isinstance(disp, FileDisplay)
    assert disp.native_size is False
    import base64
    import io

    img = Image.new("RGB", (128, 32), "blue")
    buf = io.BytesIO()
    img.save(buf, format="PNG")
    b64 = base64.b64encode(buf.getvalue()).decode("ascii")
    with caplog.at_level(logging.WARNING, logger="ledit_device"):
        Client(disp).render_image(b64)
    assert Image.open(tmp_path / "frame_000001.png").size == (64, 64)
    assert "received 128x32 frame but display is 64x64" in caplog.text
