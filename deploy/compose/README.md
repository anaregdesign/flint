# Run a disposable local issuer

Use a private development machine. The fixture exposes the issuer, two mTLS Carabiner endpoints and an unauthenticated test mailbox only on loopback. Anyone with local access to the mailbox can read the test links. Use synthetic addresses and leave production credentials out of this setup.

Install Python 3, Docker with Compose v2 or later and the [Flashlight fixture prerequisites](../../docs/flashlight.md#disposable-development-cluster). The interactive command needs free ports 8443 and 8025. The [smoke test](#smoke-test) uses separate ports. Run from the repository root.

```sh
docker build -t ghcr.io/anaregdesign/flint:local .
docker build -f worker/Dockerfile -t ghcr.io/anaregdesign/flint-worker:local .
scripts/flashlight-test.sh scripts/local.sh docker compose -f deploy/compose/compose.yaml up
```

If your network requires a private npm mirror, add `--secret id=npmrc,src=/path/to/registry-only.npmrc` to the Docker build command. Use a file containing only the approved registry setting. BuildKit mounts it during dependency installation. Keep TLS verification enabled.

The fixture sets `FLINT_NAMESPACE=flint`. To choose another name, prefix the entire command with `FLINT_NAMESPACE=flint-dev`. An explicitly empty value is invalid. Only the fixture supplies a default. Outside the fixture each Flint role needs an explicit Namespace name.

1. The [fixture](../../scripts/flashlight-test.sh) creates three Hitch Stores. The Flashlight and Whistle coordinators have separate grants for `flashlight.flint` and `whistle.flint` with the default name. The [Whistle script](../../scripts/local-whistle.sh) prepares the messaging policy before bootstrap. The fixture initializes Flashlight with `FLASHLIGHT_TTL_COLLECTIONS='["flint"]'` and starts two Carabiner RPC replicas. Each hosts both products.
   The pinned RPC-only Carabiner v0.8.0 enables `FLINT_TEST_CARABINER_TTL_WORKER=true` by default. This selects the `flashlight-ttl` Compose profile with the same image, plain `FLASHLIGHT_WORKLOADS=ttl` and plural `FLASHLIGHT_NAMESPACES`. Its coordinator mount uses the existing Flashlight principal, not the Whistle principal. See the [qualification runbook](#rpc-only-carabiner-qualification) for the public-image evidence and test overrides.
2. The local script generates disposable issuer settings, keys and certificates. Compose runs `/flint-init`, then starts the issuer, Flint Worker and a separate Carabiner Worker for Whistle delivery. The Server uses distinct mTLS identities for Flashlight and Whistle on one origin. It publishes each sealed command directly to Whistle. The Worker accepts only authenticated HTTPS Push for command execution. It has the Flashlight identity and four Push tokens. Its listener and Store ports stay private.
3. Open [Flint](https://localhost:8443) using the generated certificate in a private test profile. The script prints its path and the file path for the `blog` client's secret. Keep the hostname `localhost` and port `8443` for the OIDC issuer and WebAuthn origin. The RP ID is `localhost`.
4. Use [Mailpit](http://localhost:8025) to read the signup or recovery link. [Mailpit requires STARTTLS](https://mailpit.axllent.org/docs/configuration/runtime-options/#smtp-server) in this setup. Only the mailbox UI and API are published. The SMTP listener stays inside the fixture network.
5. Stop the foreground command with Ctrl+C. The fixture removes its labeled containers and test storage. Do not use `up -d` alone because teardown begins when the wrapped command exits. Every run starts a fresh Namespace. Test passkeys saved on your device can outlive that Namespace.

For a durable issuer use [separate credentials and storage](../../docs/flashlight.md#provision-an-issuer) and the [Kubernetes example](../kubernetes/README.md).

Whistle schedules retries on four [separately configured routes](../kubernetes/README.md#prepare-the-issuer). Each has a dedicated redrive topic and enables Continue. Link commands use `flint.mail.auth`. Notifications without links use `flint.mail.notification`. Events and deletion use `flint.events` and `flint.purge`. Each operation stays on one route even when it includes multiple effects. The interactive fixture leaves payload access and Discard disabled for every Whistle operator.

## Enroll the local administrator

Keep Compose running. In a second terminal, set the directory containing the **certificate** printed by `scripts/local.sh`. Use only the disposable fixture.

```sh
FLINT_TEST_SECRETS_DIR=/path/to/secrets python3 scripts/local-setup.py
```

The helper reads the local operator credential from its protected file and calls `POST /operator` over verified localhost HTTPS. It requests a one-use bootstrap grant for the synthetic address `admin@example.test`. The terminal receives only a path to a private HTML file outside the container mounts. The credential and grant stay out of command arguments, shell history and terminal output.

Open the file in your private test browser and follow its `/setup` link. Register a passkey, then sign in to [Administration](https://localhost:8443/admin). Completing the first enrollment closes setup. The local grant expires after five minutes. If enrollment was never completed, request another grant. Keep the HTML file private and delete it after use. The fixture also removes it on shutdown. This is a local, out-of-band handoff. A real issuer requires [independent operator verification](../../docs/administration.md#initial-enrollment-and-administrator-continuity).

## Smoke test

After building both images, run this with a Compose version that supports `!override`. You can leave an interactive fixture running. This test uses the primary Carabiner loopback port for Whistle operations, stops and restarts services, checks Flashlight TTL with Flint offline and exercises retry and redrive with an invalid event. The default RPC-only image selects a separate TTL worker, which stays running while the Flint services stop.

```sh
scripts/flashlight-test.sh scripts/local.sh scripts/compose-smoke.sh
```

The script verifies TLS, readiness, the web UI and Discovery. It checks that only the monitoring credential reads `/metrics` and that it cannot call `/operator`. It submits a signup, reads its message through Mailpit, redeems the verification link once and checks that replay fails. It also checks the private administrator setup link and file permissions, then removes that file. The test never prints a link or grant.

The script stops Mailpit before a fresh signup, checks for HTTP 503 on `mail.auth`, restarts Mailpit and waits for the message without submitting another signup. It also stops both the Flint Worker and Carabiner delivery Worker while queuing signups and verifies delivery after recovery with both Server replicas stopped. Across all four `mail.auth` partitions, the script checks for one settled publication per signup and an empty DLQ.

Only the disposable smoke run enables Discard on `flint.events.worker` and shortens its policy to two attempts with a fixed three-second delay. The test pauses that subscription, publishes a malformed job, resumes it, checks both attempts in each of two cycles and discards the synthetic dead letter.

The smoke test enables the `failover` profile. With five queued signups, it stops the issuer replicas and restarts the primary Carabiner replica. The script compares the five Whistle publication IDs through both RPC replicas before and after restart. Neither Flashlight replica may contain a matching operation result or a pending mail row before Worker execution. Both Servers remain stopped during delivery. Then the script stops Flint Worker as well, writes 145 expired challenges and one live challenge and checks that Flashlight reclaims only the expired versions. The two Flint Servers use different Carabiner replicas and share the test issuer, keys and Namespace. A temporary Compose override lets Docker assign separate loopback ports for both replicas and Mailpit. The script discovers those ports while preserving the original TLS name, `Host` and browser `Origin`. Only the smoke test passes `FLINT_TEST_SMOKE_PORT` to the setup helper.

1. Submit another signup to the first replica. Stop it after the confirmation message arrives.
2. Check the second replica's readiness and exchange the link for an enrollment grant.
3. Restart the first replica, wait for readiness and stop the second. Confirm that the recovered process rejects the spent link and accepts the grant for WebAuthn registration.

The test checks the resulting challenge, RP ID and user, then stops Flint. Each process must shut down with exit code zero. Registration with a real authenticator and gateway routing require separate checks.

### RPC-only Carabiner qualification

This is the downstream check for [Carabiner #23](https://github.com/anaregdesign/carabiner/issues/23), not a retained-storage migration. Candidate `6e72b3c` passed at Flint `1646e9b`. Both required repetitions then passed without skips against public Carabiner v0.8.0, source `5814e364cd7b682cf870660d8d1b96fbcf40ded1`, at Flint `1646e9b`. Its immutable multi-platform index is:

```text
ghcr.io/anaregdesign/carabiner@sha256:3662552241547b1e760cc57e517773d18ba5e7689c2853d0a8828e48925957cb
```

After pinning that image and enabling the matching worker, both default commands also passed at Flint `0c00359450d1c87fd22c9770e313f1552037103e`, leaving the legacy initializer unchanged. These local runs were on linux/arm64 Docker with host Go 1.26.11; they do not establish linux/amd64 execution or retained-deployment qualification.

To repeat the released-image checks, build the two Flint images above and run both commands below. They use disposable storage only and explicitly select the released Flashlight v0.23.0 initializer. If Docker needs an explicit `HITCH_FIXTURE_SUBNET`, verify a fresh unused private subnet separately before each invocation.

```sh
export GOTOOLCHAIN=go1.26.11 GOWORK=off
CARABINER_QUALIFICATION_IMAGE=ghcr.io/anaregdesign/carabiner@sha256:3662552241547b1e760cc57e517773d18ba5e7689c2853d0a8828e48925957cb
INIT=ghcr.io/anaregdesign/flashlight@sha256:335a1ec1c83dbfe0dd41b6916423456eaf46fa446f61dc7ea0bfb3b53349485b
FLINT_TEST_INIT_IMAGE="$INIT" \
  FLINT_TEST_CARABINER_IMAGE="$CARABINER_QUALIFICATION_IMAGE" \
  FLINT_TEST_CARABINER_TTL_WORKER=true \
  FLINT_TEST_OTHER_NAMESPACE=preview \
  scripts/flashlight-test.sh
FLINT_TEST_INIT_IMAGE="$INIT" \
  FLINT_TEST_CARABINER_IMAGE="$CARABINER_QUALIFICATION_IMAGE" \
  FLINT_TEST_CARABINER_TTL_WORKER=true FLINT_NAMESPACE=ci \
  scripts/flashlight-test.sh scripts/local.sh scripts/compose-smoke.sh
```

The direct fixture selects `CARABINER_WORKERS=flashlight` with `FLASHLIGHT_WORKLOADS=ttl` and a JSON `FLASHLIGHT_NAMESPACES` list, including the isolation Namespace. Compose selects the same workload with the issuer's one-element list. `FLASHLIGHT_NAMESPACE` and `FLASHLIGHT_TTL_COLLECTIONS` remain initializer settings. The legacy Flashlight initializer image stays pinned unless an explicitly qualified `FLINT_TEST_INIT_IMAGE` override is supplied.

The smoke stops the selected TTL worker, observes the expired document and live control remaining under `serve` alone, restarts that exact worker container without rerunning the offline initializer, then observes eligible-only removal through both RPC replicas. Subsequent delivery, restart, cleanup and checkpoint checks must also pass. Record the Flint and Carabiner source revisions, image IDs/digests, commands and results; compile-only or skipped tests do not satisfy these gates.

`FLINT_TEST_CARABINER_IMAGE` still accepts an explicitly selected compatible candidate or released image for testing. When testing an older image whose `serve` already collects TTL, set `FLINT_TEST_CARABINER_TTL_WORKER=false` together with that image override; do not enable `flashlight-ttl` for that run. Never infer compatibility from a tag alone.

For retained installations, follow the [upgrade and rollback ordering](../../docs/operations.md#configure-carabiner): preserve storage and initialization policy, establish the compatible TTL worker before removing the final old collector, and restore image/settings together on rollback. Do not reinitialize data or migrate live Topics.

### Timing the stopped-Server batch

The smoke prints elapsed seconds for the first and all five distinct,
verified messages. The legacy total starts immediately before the second
Whistle publication fingerprint check and includes both container lookups. The two
launch intervals start immediately before each respective `docker start`.
They include process startup. Mailpit is checked for all queued addresses
in one pass every 20 ms plus request time. Observations are taken after
sender and link validation. Repeated deliveries do not advance the count
and reused confirmation tokens fail the test. After timing, all five links
are redeemed on one Server and rejected on replay by its peer. Record the machine and
image versions when comparing runs. No timing threshold gates releases.

### Progress across partitions

After timing, the smoke uses both normal `flint.events` partitions with one
shared Whistle receiver. It pauses delivery and adds disposable publications
until both partition offsets advance. After resume, both heads must receive
an attempt before either retry. Only for this synthetic smoke route the
fixture uses two attempts separated by three seconds, then permits Discard.
The Worker rejects the invalid job bodies. The observer checks each
publication's attempts, terminal status and offset and waits for both
settled and acknowledged positions to reach their exact exclusive ends.
See the [finite progress contract](../../docs/subscribe-many.md).

### Scale matrix

To compare worker replica counts and event partitions independently, run
`FLINT_NAMESPACE=ci scripts/scale-smoke.sh all` from the repository root.
Select `1x2` or `2x2` for two slots on three Stores, then `2x9` for three
slots with nine different Store leaders. The script prints actual routes
before the delivery checks. It uses a temporary Go module and a separate
operator certificate only in the test fixture. No application depends on
Hitch or holds this certificate.

`Scale restart` prints seconds from the legacy start, immediately before
the second publication fingerprint check. Subtract `worker` for time since Flint
Worker launch or `graph` for time since Carabiner Worker launch. The
five values record first observation of each distinct message, with
duplicate checks after observation and at the end. See the
[verification notes](../../docs/verification.md#scale-checks) for the
separate assignment and retry clock. The normal smoke still uses two
partitions with no operator setup.
