"""Issue the disposable Compose administrator's setup link without printing it."""

import http.client
import json
import os
from pathlib import Path
import re
import ssl
import sys
import tempfile


def setup(cert):
    work = cert.parent.parent
    if (
        cert.name != "tls.crt"
        or cert.parent.name != "secrets"
        or work.stat().st_uid != os.getuid()
        or work.stat().st_mode & 0o077
        or "FLINT_ISSUER=https://localhost:8443" not in (work / "runtime.env").read_text().splitlines()
    ):
        sys.exit("Use the TLS certificate path printed by scripts/local.sh.")
    token = (cert.parent / "operator-token").read_text().strip()
    if not re.fullmatch(r"[A-Za-z0-9_-]{43}", token):
        sys.exit("Invalid temporary operator credential.")
    tls = ssl.create_default_context(cafile=str(cert))
    # The isolated smoke fixture publishes on a Docker-assigned loopback
    # port. Keep the verified hostname, HTTP Host and setup URL fixed.
    port = os.environ.get("FLINT_TEST_SMOKE_PORT", "8443")
    if not re.fullmatch(r"[0-9]{1,5}", port) or not 1 <= int(port) <= 65535:
        sys.exit("Invalid local fixture port.")
    conn = http.client.HTTPSConnection("localhost", int(port), timeout=10, context=tls)
    try:
        conn.request(
            "POST", "/operator",
            json.dumps({"action": "bootstrap", "email": "admin@example.test"}),
            {"Host": "localhost:8443", "Content-Type": "application/json", "Authorization": "Bearer " + token},
        )
        response = conn.getresponse()
        if response.status != 200:
            sys.exit(f"Local bootstrap failed (HTTP {response.status}). Check that setup is open.")
        grant = json.load(response)["grant"]
    finally:
        conn.close()
    if not re.fullmatch(r"[A-Za-z0-9_-]{43}", grant):
        sys.exit("Invalid setup response.")
    # The owner-only file stays outside every container mount and is removed
    # with the temporary fixture. Only its path reaches the terminal.
    with tempfile.NamedTemporaryFile(mode="w", dir=work, suffix=".html", delete=False) as page:
        page.write(
            '<!doctype html><meta name="referrer" content="no-referrer">'
            '<title>Local Flint setup</title>'
            f'<a href="https://localhost:8443/setup#grant={grant}">Set up admin@example.test</a>'
        )
    print(page.name)


if __name__ == "__main__":
    if len(sys.argv) != 1 or not os.environ.get("FLINT_TEST_SECRETS_DIR"):
        sys.exit("Set FLINT_TEST_SECRETS_DIR to the directory containing the local fixture certificate.")
    try:
        setup((Path(os.environ["FLINT_TEST_SECRETS_DIR"]) / "tls.crt").resolve())
    except (OSError, http.client.HTTPException, ValueError, TypeError, KeyError):
        sys.exit("Cannot provision this fixture. Verify the local certificate and issuer readiness.")
