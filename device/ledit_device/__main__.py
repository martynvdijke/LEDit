"""Command-line entry point.

Run as ``python -m ledit_device`` or via the ``ledit-device`` console script.
"""

import argparse
import importlib.util
import os
import sys

import websocket  # websocket-client

from . import __version__, config
from .client import Client, build_ws_url, redact_token, redact_url
from .config import log, server_url, token
from .display import make_display
from .telemetry import init_telemetry


def build_parser():
    parser = argparse.ArgumentParser(
        prog="ledit-device",
        description="LEDit RGB matrix device client",
    )
    parser.add_argument("--version", action="version", version=__version__)
    parser.add_argument(
        "--check-config",
        action="store_true",
        help="print resolved server, redacted token status, matrix size and preview mode, then exit",
    )
    parser.add_argument("--server", help="server WebSocket URL (overrides LEDIT_SERVER)")
    parser.add_argument("--token", help="device token (overrides LEDIT_TOKEN)")
    parser.add_argument("--preview-dir", help="write preview frames here (overrides LEDIT_PREVIEW_DIR)")
    parser.add_argument("--cols", type=int, help="matrix width in pixels (overrides LEDIT_COLS)")
    parser.add_argument("--rows", type=int, help="matrix height in pixels (overrides LEDIT_ROWS)")
    parser.add_argument(
        "--provision-timeout",
        type=float,
        help="seconds to wait for enrollment in Admin → Discovery (overrides LEDIT_PROVISION_TIMEOUT)",
    )
    return parser


def parse_args(argv=None):
    parser = build_parser()
    if argv is not None:
        return parser.parse_args(list(argv))
    raw = sys.argv[1:]
    # Test runners call main() directly and leave their own flags in sys.argv.
    if "PYTEST_CURRENT_TEST" in os.environ or "pytest" in os.path.basename(sys.argv[0]):
        args, _unknown = parser.parse_known_args(raw)
        return args
    return parser.parse_args(raw)


def _apply_overrides(args):
    mapping = {
        "LEDIT_SERVER": args.server,
        "LEDIT_TOKEN": args.token,
        "LEDIT_PREVIEW_DIR": args.preview_dir,
        "LEDIT_COLS": None if args.cols is None else str(args.cols),
        "LEDIT_ROWS": None if args.rows is None else str(args.rows),
        "LEDIT_PROVISION_TIMEOUT": (
            None if args.provision_timeout is None else str(args.provision_timeout)
        ),
    }
    for env_name, value in mapping.items():
        if value is not None:
            os.environ[env_name] = value


def _has_rgbmatrix():
    try:
        return importlib.util.find_spec("rgbmatrix") is not None
    except Exception:
        return "rgbmatrix" in sys.modules


def check_config(args):
    """Resolve configuration without touching telemetry or the network."""
    server = (args.server if args.server is not None else server_url()).rstrip("/")
    if args.token is not None:
        token_value = args.token.strip() or None
    else:
        token_value = config.token_optional()
    if token_value:
        token_display = redact_token(token_value)
    else:
        token_display = "(none — will advertise for enrollment in Admin → Discovery)"
    cols = args.cols if args.cols is not None else config.env_int("LEDIT_COLS", 64)
    rows = args.rows if args.rows is not None else config.env_int("LEDIT_ROWS", 64)
    preview_dir = (
        args.preview_dir if args.preview_dir is not None else os.getenv("LEDIT_PREVIEW_DIR")
    )
    if preview_dir:
        preview_line = "preview: dir=%s mode=file" % preview_dir
    elif _has_rgbmatrix():
        preview_line = "preview: dir=(none) mode=matrix"
    else:
        preview_line = (
            "preview: dir=/tmp/ledit_frames mode=file fallback "
            "(rpi-rgb-led-matrix not installed; set LEDIT_PREVIEW_DIR to override)"
        )
    print("server: %s" % server)
    print("token: %s" % token_display)
    print("matrix: %dx%d" % (cols, rows))
    print(preview_line)


def main(argv=None):
    args = parse_args(argv)
    if args.check_config:
        check_config(args)
        return
    _apply_overrides(args)

    telemetry = init_telemetry()
    buttons = None
    client = None
    adv = None
    hub = None
    try:
        token_value = config.token_optional()
        if not token_value:
            # Discovery + provisioning mode
            try:
                from .discovery import fingerprint, new_nonce, start_advertising, provision

                fp = fingerprint()
                nonce = new_nonce()
                timeout = config.provision_timeout()
                log(
                    "info",
                    "provisioning device fingerprint=%s server=%s — waiting for enrollment "
                    "in Admin → Discovery (Ctrl-C to cancel)" % (fp, server_url()),
                )
                adv = start_advertising(fp, nonce)
                try:
                    tok = provision(server_url(), fp, nonce, interval=2.0, timeout=timeout)
                except KeyboardInterrupt:
                    log("info", "provisioning cancelled")
                    return
                if tok:
                    token_value = tok
                else:
                    log(
                        "error",
                        "provisioning timed out after %ss — enroll this device in Admin → Discovery "
                        "and restart, or set LEDIT_TOKEN from Admin → Devices" % timeout,
                    )
                    # fallback to original token() which will exit with message
                    token_value = token()
            except SystemExit:
                raise
            except KeyboardInterrupt:
                log("info", "provisioning cancelled")
                return
            except Exception:
                token_value = token()
        server = server_url()
        url = build_ws_url(server, token_value)

        display = make_display()
        client = Client(display)
        log(
            "info",
            "connecting to %s (matrix %dx%d)"
            % (redact_url(server, token_value), display.width, display.height),
        )

        ws = websocket.WebSocketApp(
            url,
            on_message=client.on_message,
            on_error=client.on_error,
            on_close=client.on_close,
            on_open=client.on_open,
            on_reconnect=client.on_reconnect,
        )
        try:  # pragma: no cover - hardware wiring, tested via mock
            from .buttons import ButtonHandler  # pragma: no cover
            from .inputs import InputHub  # pragma: no cover

            hub = InputHub(sender=client.send_input_json)  # pragma: no cover
            client.set_input_hub(hub)  # pragma: no cover
            hub.start()  # pragma: no cover

            buttons = ButtonHandler(hub=hub)  # pragma: no cover
            buttons.start()  # pragma: no cover
        except Exception:  # pragma: no cover
            pass  # pragma: no cover
        # run_forever with reconnect=True keeps the device online across drops.
        ws.run_forever(ping_interval=30, ping_timeout=10, reconnect=5)
    finally:
        if adv is not None:
            try:
                from .discovery import stop_advertising

                stop_advertising(adv)
            except Exception:
                pass
        if client is not None:  # pragma: no cover
            try:  # pragma: no cover
                client.close()  # pragma: no cover
            except Exception:  # pragma: no cover
                pass  # pragma: no cover
        if buttons is not None:  # pragma: no cover
            try:  # pragma: no cover
                buttons.close()  # pragma: no cover
            except Exception:  # pragma: no cover
                pass  # pragma: no cover
        if hub is not None:  # pragma: no cover
            try:  # pragma: no cover
                hub.close()  # pragma: no cover
            except Exception:  # pragma: no cover
                pass  # pragma: no cover
        telemetry.shutdown()


if __name__ == "__main__":
    main()
