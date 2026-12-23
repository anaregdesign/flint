# Flashlight storage

Each Flint issuer uses **one** Namespace for both products. For example, `FLINT_NAMESPACE=flint` selects `flashlight.flint` for the `flint` collection and `whistle.flint` for delivery. Initialize each destination once. An invalid name or failed index probe stops startup.

The [persistence contract](external-specification.md#flashlight-persistence-contract) references Flashlight Server v0.22.0, Flashlight Go SDK v0.17.0 and Hitch Store v0.24.0. Both Flashlight components use Protobuf v0.12.0. The fixture now pins Carabiner v0.8.0 with Flashlight Server v0.23.0 and a separate TTL worker. Both the unchanged v0.22.0 initializer and an explicit v0.23.0 initializer override passed the [downstream qualification](../deploy/compose/README.md#rpc-only-carabiner-qualification). Revalidate before upgrading any component.

## Disposable development cluster

Run from the repository root with Bash, a local Docker daemon on a Unix socket, OpenSSL with `req -addext`, curl and the [server Go toolchain](../server/go.mod). The [fixture](../scripts/flashlight-test.sh) pins the multi-platform server images by digest. First use requires access to GHCR.

```sh
scripts/flashlight-test.sh
```

The [fixture helper](../server/integration/fixturens/main.go) resolves the selected Namespace. The script starts three Hitch Stores on an isolated Docker network, provisions separate Keyspaces for Flashlight and Whistle, initializes the selected Namespace once and waits for two Carabiner replicas. The integration tests use both replicas for concurrent decisions. Normal Go tests skip live tests outside the fixture. The script removes its disposable resources on exit.

If Docker exhausts its default address pools, set `HITCH_FIXTURE_SUBNET` to an unused private subnet, for example `10.211.178.0/24`, for this command.

For the optional isolation test only, run `FLINT_TEST_OTHER_NAMESPACE=preview scripts/flashlight-test.sh`. This adds a second temporary Namespace. It checks identical keys, guards and continuation tokens across Namespaces, plus publication lookup after restarting one Carabiner replica. The script ignores this test setting when starting a local issuer or any other foreground command.

Pass a foreground command to use the cluster for a synthetic account test.

```sh
scripts/flashlight-test.sh sh -ec '
  cd server
  go test -mod=readonly -count=1 -v -run "^TestFlashlightOIDC$" ./integration
'
```

Host processes inherit the endpoint and three credential paths below, the selected `FLINT_NAMESPACE` and a second loopback endpoint in `FLINT_TEST_FLASHLIGHT_PEER_URL`. For a Docker client, join `FLINT_TEST_FLASHLIGHT_NETWORK`, use `FLINT_TEST_CARABINER_INTERNAL_URL` and mount `FLINT_TEST_FLASHLIGHT_TLS_DIR` read-only. It contains `ca.pem`, `cert.pem` and `key.pem`. The [local Compose setup](../deploy/compose/README.md) does this for Flint. Stop custom containers before the command exits. Use synthetic accounts only. Fixture credentials and storage are disposable.

## Provision an issuer

1. For a new issuer reserve two empty Keyspaces on a private Hitch cluster. With `FLINT_NAMESPACE=flint` set `FLASHLIGHT_NAMESPACE=flint` for the initializer. Grant the Flashlight coordinator access on every Store. For example, include `coordinator/issuer=flashlight.flint` in `HITCH_STORE_KEYSPACE_GRANTS` for principal `issuer`. Separately authorize the Whistle coordinator for `whistle.flint` and its [messaging policy](operations.md#configure-whistle). Use the same Hitch connection settings for the initializer and servers. Keep Hitch credentials out of Flint.
   - For Direct mode set `FLASHLIGHT_HITCH_MODE=direct`, provide `FLASHLIGHT_HITCH_SEEDS` and mount the Store CA, a coordinator certificate (for example `hitch://coordinator/issuer`) and its key. All advertised Store origins must be reachable.
   - For Gateway mode set `FLASHLIGHT_HITCH_MODE=gateway` and `FLASHLIGHT_HITCH_ENDPOINT` to the Gateway HTTPS origin. Omit the seeds. Mount the Gateway CA, a client certificate (for example `hitch://client/issuer`) and its key. Authorize that client for the selected Keyspace on every Gateway and map it to the same coordinator ID. Mount the coordinator key only on the Gateways.
2. With the selected Hitch settings and credentials, run the matching image's `/usr/local/bin/flashlight-init` **once**. Set `FLASHLIGHT_TTL_COLLECTIONS='["flint"]'` and pass the following JSON as `FLASHLIGHT_INDEXES`. The catalog is established at initialization. A failed or uncertain initialization requires inspecting that Keyspace before doing anything else.

```json
[
  {"collection":"flint","name":"by_expiry","fields":[{"path":["expiry_ms"],"type":"int64"}]},
  {"collection":"flint","name":"by_audit_expiry","fields":[{"path":["audit_order"],"type":"int64"}]}
]
```

3. Register the Namespace on every Carabiner `serve` replica with the same logical name. For example set `FLASHLIGHT_NAMESPACES='["flint"]'`. Use a server certificate covering the private endpoint, the Document client CA and an exact URI SAN allowlist such as `FLASHLIGHT_TLS_DOCUMENT_CLIENT_URIS='["spiffe://example.internal/flint"]'`. With RPC-only Carabiner v0.8.0, select a separate Flashlight worker with `CARABINER_MODE=worker`, `CARABINER_WORKERS=flashlight`, `FLASHLIGHT_WORKLOADS=ttl`, `FLASHLIGHT_NAMESPACES='["flint"]'` and the same authorized `FLASHLIGHT_HITCH_*` connection. Singular `FLASHLIGHT_NAMESPACE` belongs to initialization, not worker runtime selection. The worker must use the existing Namespace and Keyspace grant, without RPC listener or TLS listener settings. The [qualification runbook](../deploy/compose/README.md#rpc-only-carabiner-qualification) records the verified public image.
4. Give every Flint replica the same logical endpoint and Namespace setting. Startup probes both named indexes. Verify their definitions against the initialization manifest. Every authorized Document client can access all Namespaces registered in its Runtime. Only share an endpoint with trusted services. Enforce user permissions at the calling service.

| Flint variable | Value |
| --- | --- |
| `FLINT_CARABINER_URL` | Private HTTPS origin, for example `https://carabiner:8080` |
| `FLINT_NAMESPACE` | Required logical name matching both product registrations. See [name validation](configuration.md#runtime-settings). |
| `FLINT_CARABINER_CA_FILE` | PEM trust bundle for the Carabiner origin |
| `FLINT_FLASHLIGHT_CERT_FILE` | PEM client chain, leaf first, with an authorized URI SAN |
| `FLINT_FLASHLIGHT_KEY_FILE` | Matching private key, separate from issuer TLS and OIDC signing keys |

Flint checks the server name and CA, requires TLS 1.3 and does not follow redirects. Mount keys read-only. Restart clients after replacing their files. For CA rotation, overlap old and new trust until every client has reconnected successfully.

## Replacing a replica

Keep every replica on the same storage release, Namespace registration and principal grants. Never initialize populated storage. Verify records and both indexes before admitting traffic. See [restore](operations.md#backup-and-restore) for recovery.

## Administrator inventory

Retain this catalog. Account, session and mail discovery use `List` with an empty field mask. Audit discovery uses the existing synchronous index. Flint fetches and decrypts only candidates for the selected view. A filtered page may have no results and still have a continuation. See the [bounded read and upgrade contract](admin-storage.md).

Fence all writers during offline initialization. During offline initialization, `/flint-init` counts preexisting administrators in pages before creating the durable `admin-state` guard. A suspended administrator closes setup. A missing or interrupted census cannot open the service. Never erase this marker to repeat setup.

## Data and recovery

- The adapter stores encrypted application bytes in an unpadded base64 field. Opaque record IDs, expiry metadata and version times remain visible to the backend. Keep the data key recoverable separately from the backup.
- Enable TTL on the `flint` collection during initialization. The exact application deadline stays in `expires`. The adapter sets Flashlight TTL only on [eligible versions](commands.md#fj-06--quiescence-and-migration), rounding up to microseconds. Keep the existing `expiry_ms` index for catalog compatibility; it is not a source for deletion. No Flint application sweep is required. With RPC-only Carabiner `serve`, keep a separate Carabiner Flashlight TTL worker running. Start it before removing the last older collector, and roll the worker image and its settings back together with the serving image. Never rerun initialization on populated storage.
- Only audit rows have `audit_order`, the negative expiry in milliseconds. With constant retention the index returns recent events first, using the ID to break ties. Changing retention can change the order relative to event time.
- A single-key `BatchGet` distinguishes a missing document from an unavailable Namespace. A failed version guard on a missing document and a removed Namespace can both return `NOT_FOUND` on `Apply`. In that case a read-only check verifies routing without retrying the write.
- One guarded `Apply` includes all effects and dependencies of a decision. Allow for encryption, base64 and Protobuf overhead in the 256 KiB document limit. Synchronous indexes also count against the expanded Hitch transaction budget. The adapter never divides an oversized batch. A missing receipt after a lost reply is inconclusive. See [atomic changes](external-specification.md#atomic-changes).
- For a [Hitch restore](https://github.com/anaregdesign/flashlight/blob/8db120a125109cfff3e08aeada20010224b73afd/docs/operations.md), fence all writers and stop traffic first. Restore in isolation. Follow [the continuity checks](external-specification.md#failures-and-restore) before binding the same issuer with a new history. A snapshot alone cannot prove continuity of subjects, deletions and revocations. Keep the issuer offline if evidence is incomplete.
