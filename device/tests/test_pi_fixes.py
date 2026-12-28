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
