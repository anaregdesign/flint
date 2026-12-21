# Run a disposable local issuer

Use a private development machine. The fixture exposes the issuer and an unauthenticated test mailbox only on loopback. Anyone with local access to the mailbox can read the test links. Use synthetic addresses and leave production credentials out of this setup.

Install Python 3, Docker with Compose v2 or later and the [Flashlight fixture prerequisites](../../docs/flashlight.md#disposable-development-cluster). The interactive command needs free ports 8443 and 8025. The [smoke test](#smoke-test) uses separate ports. Run from the repository root.

```sh
docker build -t ghcr.io/anaregdesign/flint:local .
docker build -f worker/Dockerfile -t ghcr.io/anaregdesign/flint-worker:local .
scripts/flashlight-test.sh scripts/local.sh docker compose -f deploy/compose/compose.yaml up
```

If your network requires a private npm mirror, add `--secret id=npmrc,src=/path/to/registry-only.npmrc` to the Docker build command. Use a file containing only the approved registry setting. BuildKit mounts it during dependency installation. Keep TLS verification enabled.

By default, the fixture provisions only the `flint` database. To choose a different name, prefix the entire startup command with `FLINT_FLASHLIGHT_DATABASE=identity-dev`. Both Flashlight servers and the issuer use that single database. Leave the variable unset for the default. An explicitly empty value is invalid.

1. The outer script creates a replicated Hitch cluster, initializes the selected database and starts two Flashlight servers. The local script prepares disposable issuer configuration, keys and certificates. Compose runs /flint-init before the two independent Flint services. The Server and Worker connect to Flashlight using mTLS. A separate Hitch v0.19.0 cluster serves Whistle v0.3.1. The [local provisioning script](../../scripts/local-whistle.sh) prepares its policy and distinct credentials. No Worker, Whistle or Store port is published. The fixture uses a five-second Tick. Allow time for election, Push and mail delivery.
2. Open [Flint](https://localhost:8443) using the generated certificate in a private test profile. The script prints its path and the file path for the `blog` client's secret. Keep the hostname `localhost` and port `8443` for the OIDC issuer and WebAuthn origin. The RP ID is `localhost`.
3. Use [Mailpit](http://localhost:8025) to read the signup or recovery link. [Mailpit requires STARTTLS](https://mailpit.axllent.org/docs/configuration/runtime-options/#smtp-server) in this setup. Only the mailbox UI and API are published. The SMTP listener stays inside the fixture network.
4. Stop the foreground command with Ctrl+C. The fixture removes its labeled containers and test storage. Do not use `up -d` alone because teardown begins when the wrapped command exits. Every run starts a fresh database. Test passkeys saved on your device can outlive that database.

For a durable issuer use [separate credentials and storage](../../docs/flashlight.md#provision-an-issuer) and the [Kubernetes example](../kubernetes/README.md).

Whistle schedules retries on five [separately configured routes](../kubernetes/README.md#prepare-the-issuer). Each has a dedicated redrive topic. Links use `flint.mail.auth` and all other mail uses `flint.mail.notification`. The fixture leaves payload access and Discard disabled for every Whistle operator.

## Enroll the local administrator

Keep Compose running. In a second terminal, set the directory containing the **certificate** printed by `scripts/local.sh`. Use only the disposable fixture.

```sh
FLINT_TEST_SECRETS_DIR=/path/to/secrets python3 scripts/local-setup.py
```

The helper reads the local operator credential from its protected file and calls `POST /operator` over verified localhost HTTPS. It requests a one-use bootstrap grant for the synthetic address `admin@example.test`. The terminal receives only a path to a private HTML file outside the container mounts. The credential and grant stay out of command arguments, shell history and terminal output.

Open the file in your private test browser and follow its `/setup` link. Register a passkey, then sign in to [Administration](https://localhost:8443/admin). Completing the first enrollment closes setup. The local grant expires after five minutes. If enrollment was never completed, request another grant. Keep the HTML file private and delete it after use. The fixture also removes it on shutdown. This is a local, out-of-band handoff. A real issuer requires [independent operator verification](../../docs/administration.md#initial-enrollment-and-administrator-continuity).

## Smoke test

After building both images, run this with a Compose version that supports `!override`. You can leave an interactive fixture running. This test publishes a temporary Whistle port on loopback only, stops and restarts services, drains 145 expired records and exercises retry and redrive with an invalid event.

```sh
scripts/flashlight-test.sh scripts/local.sh scripts/compose-smoke.sh
```

The script verifies TLS, readiness, the web UI and Discovery. It checks that only the monitoring credential reads `/metrics` and that it cannot call `/operator`. It submits a signup, reads its message through Mailpit, redeems the verification link once and checks that replay fails. It also checks the private administrator setup link and file permissions, then removes that file. The test never prints a link or grant.

The script stops Mailpit before a fresh signup, checks for HTTP 503 on `mail.auth`, restarts Mailpit and waits for the message without submitting another signup. It also shuts down Whistle while queuing signups and verifies delivery after recovery with both Server replicas stopped. Across all four `mail.auth` partitions, the script checks for one settled publication per signup and an empty DLQ.

Only the disposable smoke run enables Discard on `flint.events.worker` and shortens its policy to two attempts with a fixed 250 ms delay. The test pauses that subscription, publishes a malformed job, resumes it, checks both attempts in each of two cycles and discards the synthetic dead letter.

The smoke test enables the `failover` profile. Both replicas share the test issuer, keys and database. A temporary Compose override lets Docker assign separate loopback ports for both replicas and Mailpit. The script discovers those ports while preserving the original TLS name, `Host` and browser `Origin`. Only the smoke test passes `FLINT_TEST_SMOKE_PORT` to the setup helper.

1. Submit another signup to the first replica. Stop it after the confirmation message arrives.
2. Check the second replica's readiness and exchange the link for an enrollment grant.
3. Restart the first replica, wait for readiness and stop the second. Confirm that the recovered process rejects the spent link and accepts the grant for WebAuthn registration.

The test checks the resulting challenge, RP ID and user, then stops Flint. Each process must shut down with exit code zero. Registration with a real authenticator and gateway routing require separate checks.
