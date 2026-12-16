# Run a disposable local issuer

Use a private development machine. The fixture exposes the issuer and an unauthenticated test mailbox only on loopback. Anyone with local access to the mailbox can read the test links. Use synthetic addresses and leave production credentials out of this setup.

Install Python 3, Docker with Compose v2 and the [Flashlight fixture prerequisites](../../docs/flashlight.md#disposable-development-cluster). Free ports 8443 and 8025. Run from the repository root.

```sh
docker build -t ghcr.io/anaregdesign/flint:local .
scripts/flashlight-test.sh scripts/local.sh docker compose -f deploy/compose/compose.yaml up
```

If your network requires a private npm mirror, add `--secret id=npmrc,src=/path/to/registry-only.npmrc` to the Docker build command. Use a file containing only the approved registry setting. BuildKit mounts it during dependency installation. Keep TLS verification enabled.

1. The outer script creates an empty replicated Hitch database and two Flashlight servers. The local script prepares disposable issuer configuration, keys and certificates. Compose uses the local Flint image and connects to Flashlight with the fixture's Document client certificate.
2. Open [Flint](https://localhost:8443) using the generated certificate in a private test profile. The script prints its path and the file path for the `blog` client's secret. Keep the hostname `localhost` and port `8443` for the OIDC issuer and WebAuthn origin. The RP ID is `localhost`.
3. Use [Mailpit](http://localhost:8025) to read the signup or recovery link. [Mailpit requires STARTTLS](https://mailpit.axllent.org/docs/configuration/runtime-options/#smtp-server) in this setup. Only the mailbox UI and API are published. The SMTP listener stays inside the fixture network.
4. Stop the foreground command with Ctrl+C. The fixture removes its labeled containers and test storage. Do not use `up -d` alone because teardown begins when the wrapped command exits. Every run starts a fresh database. Test passkeys saved on your device can outlive that database.

For a durable issuer use [separate credentials and storage](../../docs/flashlight.md#provision-an-issuer) and the [Kubernetes example](../kubernetes/README.md).

## Smoke test

After building the image, run this instead of the interactive command.

```sh
scripts/flashlight-test.sh scripts/local.sh scripts/compose-smoke.sh
```

The script verifies TLS, readiness, the web UI and Discovery. It submits a signup, reads its message through Mailpit, redeems the verification link once and checks that replay fails. The test never prints the link or grant.

The smoke test enables the `failover` profile. Both replicas share the issuer, keys and database. It reaches the second replica on a random loopback port while preserving the original TLS name, `Host` and `Origin`.

1. Submit a second signup to the first replica. Stop it after the confirmation message arrives.
2. Check the second replica's readiness and exchange the link for an enrollment grant.
3. Restart the first replica, wait for readiness and stop the second. Confirm that the recovered process rejects the spent link and accepts the grant for WebAuthn registration.

The test checks the resulting challenge, RP ID and user, then stops Flint. Each process must shut down with exit code zero. Registration with a real authenticator and gateway routing require separate checks.
