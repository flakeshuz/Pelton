#!/usr/bin/env python3
"""Package a Windows Pelton web binary and its embedded assets into one .py file."""

import argparse
import base64
import hashlib
import lzma
import textwrap
from pathlib import Path


LAUNCHER = '''#!/usr/bin/env python3
import base64
import hashlib
import http.client
import json
import lzma
import os
import signal
import subprocess
import sys
import tempfile
import time
import webbrowser
from pathlib import Path

_BACKEND_SHA256 = "@SHA256@"
_BACKEND_SIZE = @SIZE@
_BACKEND_B85 = (
@PAYLOAD@
)
_PORT = 8086
_URL = f"http://127.0.0.1:{_PORT}/"
_READY_MARKER = b'<meta name="pelton-runtime" content="web">'


def _embedded_backend():
    print(f"Decoding embedded Windows backend ({_BACKEND_SIZE:,} bytes)...", flush=True)
    compressed = base64.b85decode("".join(_BACKEND_B85).encode("ascii"))
    backend = lzma.decompress(compressed)
    if hashlib.sha256(backend).hexdigest() != _BACKEND_SHA256:
        raise RuntimeError("Embedded Pelton executable failed its integrity check")
    print("Backend integrity check passed.", flush=True)
    return backend


def _wait_until_ready(process):
    deadline = time.monotonic() + 120
    last_error = "no response from Pelton"
    while time.monotonic() < deadline:
        code = process.poll()
        if code is not None:
            raise RuntimeError(
                f"Pelton exited before the web server was ready (exit code {code})"
            )
        try:
            connection = http.client.HTTPConnection("127.0.0.1", _PORT, timeout=2)
            connection.request("GET", "/")
            response = connection.getresponse()
            body = response.read()
            cookie = response.getheader("Set-Cookie", "")
            connection.close()
            if (
                response.status == 200
                and _READY_MARKER in body
                and cookie.startswith("pelton_web=")
            ):
                return
            last_error = f"unexpected readiness response: HTTP {response.status}"
        except (OSError, http.client.HTTPException) as error:
            last_error = str(error)
        time.sleep(0.5)
    raise TimeoutError(f"Pelton did not start within 120 seconds: {last_error}")


def _stop(process):
    if process.poll() is not None:
        return
    try:
        process.send_signal(signal.CTRL_BREAK_EVENT)
        process.wait(timeout=10)
    except (OSError, subprocess.TimeoutExpired):
        process.terminate()
        try:
            process.wait(timeout=10)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait()


def _runtime_root():
    configured = os.environ.get("PELTON_LAUNCH_DIR")
    if configured:
        root = Path(configured).expanduser()
    else:
        local_app_data = Path(
            os.environ.get("LOCALAPPDATA", Path.home() / "AppData" / "Local")
        )
        root = local_app_data / "Pelton" / "runtime"
    root.mkdir(parents=True, exist_ok=True)
    return root


def main():
    if os.name != "nt":
        raise RuntimeError("This launcher contains a Windows x64 build of Pelton")

    runtime_root = _runtime_root()
    print(f"Preparing Pelton's temporary npm package under {runtime_root}...", flush=True)
    with tempfile.TemporaryDirectory(prefix="web-", dir=runtime_root) as directory:
        working_directory = Path(directory)
        executable = working_directory / "pelton-web.exe"
        backend = _embedded_backend()
        executable.write_bytes(backend)
        print(f"Extracted backend to {executable} ({len(backend):,} bytes).", flush=True)
        (working_directory / "package.json").write_text(
            json.dumps(
                {
                    "name": "pelton-web-launcher",
                    "version": "1.0.0",
                    "private": True,
                    "scripts": {"start": f'"{executable}" web'},
                }
            ),
            encoding="utf-8",
        )
        print(f"Starting `npm --loglevel verbose start` on port {_PORT}...", flush=True)
        environment = os.environ.copy()
        environment["PELTON_WEB_PORT"] = str(_PORT)
        process = subprocess.Popen(
            "npm --loglevel verbose start",
            cwd=working_directory,
            env=environment,
            shell=True,
            creationflags=subprocess.CREATE_NEW_PROCESS_GROUP,
        )
        try:
            _wait_until_ready(process)
            print(f"Pelton is ready at {_URL}. Press Ctrl+C here to stop it.", flush=True)
            if webbrowser.open(_URL, new=2):
                print("Opened the default browser.", flush=True)
            else:
                print(f"Open this address in your browser: {_URL}")
            exit_code = process.wait()
            print(f"Pelton stopped with exit code {exit_code}.", flush=True)
        except KeyboardInterrupt:
            print("Stopping Pelton...", flush=True)
        finally:
            _stop(process)


if __name__ == "__main__":
    try:
        main()
    except (OSError, RuntimeError, TimeoutError) as error:
        print(f"Pelton launcher: {error}", file=sys.stderr)
        raise SystemExit(1) from error
'''


def render_launcher(executable):
    if not executable.startswith(b"MZ"):
        raise ValueError("input must be a Windows executable")
    encoded = base64.b85encode(lzma.compress(executable, preset=6)).decode("ascii")
    payload = "\n".join(
        "    " + repr(chunk) for chunk in textwrap.wrap(encoded, width=100)
    )
    return (
        LAUNCHER.replace("@SHA256@", hashlib.sha256(executable).hexdigest())
        .replace("@SIZE@", str(len(executable)))
        .replace("@PAYLOAD@", payload)
    )


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", required=True, type=Path)
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()

    source = render_launcher(args.binary.read_bytes())
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_text(source, encoding="ascii", newline="\n")
    print(f"Wrote {args.output} ({args.output.stat().st_size:,} bytes)")


if __name__ == "__main__":
    main()
