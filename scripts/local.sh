#!/usr/bin/env bash
# Generate disposable credentials for exactly one local, isolated database.
set -euo pipefail
FLINT_TEST_FLASHLIGHT_NETWORK=${FLINT_TEST_FLASHLIGHT_NETWORK:-}
if [[ -z "$FLINT_TEST_FLASHLIGHT_NETWORK" || $# == 0 ]]; then
  echo 'Run scripts/flashlight-test.sh scripts/local.sh <command> from the repository root.' >&2
  exit 1
fi
umask 077
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
export FLINT_TEST_SECRETS_DIR="$work/secrets"
export FLINT_TEST_CONFIG_FILE="$work/runtime.env"
mkdir -p "$FLINT_TEST_SECRETS_DIR"
cat > "$FLINT_TEST_CONFIG_FILE" <<EOF
FLINT_ISSUER=https://localhost:8443
FLINT_HISTORY=$(openssl rand -hex 16)
FLINT_RP_NAME=Anareg ID
FLINT_LISTEN=:8443
FLINT_SESSION_IDLE_TIMEOUT=15m
FLINT_SESSION_MAX_LIFETIME=8h
FLINT_CODE_TTL=60s
FLINT_FLOW_TTL=10m
FLINT_ID_TOKEN_TTL=5m
FLINT_ACCESS_TOKEN_TTL=10m
FLINT_LINK_TTL=15m
FLINT_GRANT_TTL=5m
FLINT_CHALLENGE_TTL=2m
FLINT_PROOF_TTL=2m
FLINT_AUDIT_TTL=168h
FLINT_RECEIPT_TTL=24h
FLINT_NOTIFICATION_TTL=24h
FLINT_RETRY_INTERVAL=30s
FLINT_RATE_WINDOW=1m
FLINT_RATE_LIMIT=30
FLINT_SIGNUP_PAUSED=false
FLINT_SEND_COOLDOWN=30s
FLINT_SEND_LIMIT=60
FLINT_RECOVERY_RESERVE=15
FLINT_MAX_KEYS=8
FLINT_SMTP_ADDR=mailpit:1025
FLINT_SMTP_FROM=no-reply@flint.example
EOF
(
 cd "$FLINT_TEST_SECRETS_DIR"
 openssl req -newkey rsa:2048 -nodes -x509 -days 2 -keyout tls.key -out tls.crt \
   -subj /CN=localhost -addext 'subjectAltName=DNS:localhost,DNS:mailpit' 2>/dev/null
 openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 -out "$work/sign.pem" 2>/dev/null
 python3 - "$work" <<'PY'
import base64, hashlib, json, pathlib, secrets, sys
tmp=pathlib.Path(sys.argv[1])
for file in ['operator-token','data-key','metrics-token']:
    pathlib.Path(file).write_text(secrets.token_urlsafe(32))
client_secret=secrets.token_urlsafe(32)
(tmp/'blog-client-secret').write_text(client_secret)
secret_hash=base64.urlsafe_b64encode(hashlib.sha256(client_secret.encode()).digest()).decode().rstrip('=')
pathlib.Path('clients.json').write_text(json.dumps({'revision':1,'clients':[{
    'client_id':'blog','client_name':'Local blog','redirect_uris':['https://blog.localhost:8444/callback'],
    'scope':'openid email profile','claims':['email','email_verified','nickname'],
    'client_secret_sha256':secret_hash,'token_endpoint_auth_method':'client_secret_basic',
    'sector_owner':'local','enabled':True}]}))
pathlib.Path('signing-keys.json').write_text(json.dumps({'revision':1,'active_kid':'local',
    'keys':[{'kid':'local','pem':(tmp/'sign.pem').read_text()}]}))
PY
 # The parent directory remains private. Only this fixture mounts these files.
 chmod 755 .
 chmod 444 tls.crt tls.key clients.json signing-keys.json operator-token data-key metrics-token
)
source scripts/local-whistle.sh
export FLINT_TEST_CLIENT_SECRET_FILE="$work/blog-client-secret"
echo "Disposable client secret file: $FLINT_TEST_CLIENT_SECRET_FILE" >&2
echo "Disposable local TLS certificate: $FLINT_TEST_SECRETS_DIR/tls.crt" >&2
"$@"
