# Flashlight storage

Each Flint issuer uses **one** Flashlight database. A database groups collections and maps to a Hitch Keyspace of the same name. Flint uses the `flint` collection inside the selected database. Flashlight maintains its synchronous indexes and Hitch Stores hold the replicated data.

Leave `FLINT_FLASHLIGHT_DATABASE` unset to use the default database `flint`. To use another registered database, set the variable on every Flint replica, for example `FLINT_FLASHLIGHT_DATABASE=identity-prod`. This selects `identity-prod` alone and keeps the collection named `flint`. Flint reads the setting once at startup. An invalid name or failed index probe stops startup. There is no fallback to another database.

Use Flashlight Server v0.12.0, Flashlight Go SDK v0.11.0 and Hitch Store v0.17.0 for this [persistence contract](external-specification.md#flashlight-persistence-contract). The SDK and Server both use the existing Flashlight Protobuf module v0.10.0. Revalidate before upgrading any component.

## Disposable development cluster

Run from the repository root with Bash, a local Docker daemon on a Unix socket, OpenSSL with `req -addext`, curl and the [server Go toolchain](../server/go.mod). The [fixture](../scripts/flashlight-test.sh) pins the multi-platform server images by digest. First use requires access to GHCR.

```sh
scripts/flashlight-test.sh
```

The [fixture helper](../server/integration/fixturedb/main.go) resolves the name through the same Go configuration code as Flint. The script starts three Hitch Stores on an isolated Docker network. It grants the Flashlight coordinator access only to the provisioned Keyspaces. The initializer and both Flashlight servers use Direct mode. The script initializes the selected database once, starts both servers and waits for authenticated readiness. The Go integration tests use different servers for concurrent decisions. Normal `go test` skips live tests outside the fixture. The fixture removes its containers, anonymous volumes, network and temporary credentials on exit.

If Docker exhausts its default address pools, set `HITCH_FIXTURE_SUBNET` to an unused private subnet, for example `10.211.178.0/24`, for this command.

For the optional isolation test only, run `FLINT_TEST_FLASHLIGHT_OTHER_DATABASE=isolation-test scripts/flashlight-test.sh`. This adds a second temporary database for testing identical keys, guards and continuation tokens across databases. The script ignores this test setting when starting a local issuer or any other foreground command.

To use the cluster as a local database, pass a foreground command. For example, check readiness with the temporary Document certificate or run one test from the same repository.

```sh
scripts/flashlight-test.sh sh -ec '
  curl --fail --silent --show-error --noproxy "*" \
    --cacert "$FLINT_FLASHLIGHT_CA_FILE" --cert "$FLINT_FLASHLIGHT_CERT_FILE" \
    --key "$FLINT_FLASHLIGHT_KEY_FILE" "$FLINT_FLASHLIGHT_URL/readyz"
'
scripts/flashlight-test.sh sh -ec '
  cd server
  go test -mod=readonly -count=1 -v -run "^TestFlashlightOIDC$" ./integration
'
```

Host processes inherit the endpoint and three credential paths below, any explicit `FLINT_FLASHLIGHT_DATABASE` and a second loopback endpoint in `FLINT_TEST_FLASHLIGHT_PEER_URL`. For a Docker client, join `FLINT_TEST_FLASHLIGHT_NETWORK`, use `FLINT_TEST_FLASHLIGHT_INTERNAL_URL` and mount `FLINT_TEST_FLASHLIGHT_TLS_DIR` read-only. It contains `ca.pem`, `cert.pem` and `key.pem`. The [local Compose setup](../deploy/compose/README.md) does this for Flint. Stop custom containers before the command exits. Use synthetic accounts only. Fixture credentials and storage are disposable.

## Provision an issuer

1. For a new issuer, reserve an empty Keyspace in a private Hitch cluster. Set `FLASHLIGHT_DATABASE` to the selected name for the initializer. Grant the Flashlight coordinator access on every Store. For example, include `coordinator/issuer=flint` in `HITCH_STORE_KEYSPACE_GRANTS` for principal `issuer` and database `flint`. Select the same Hitch connection settings for the initializer and servers. Keep Hitch credentials out of Flint.
   - For Direct mode set `FLASHLIGHT_HITCH_MODE=direct`, provide `FLASHLIGHT_HITCH_SEEDS` and mount the Store CA, a coordinator certificate (for example `hitch://coordinator/issuer`) and its key. All advertised Store origins must be reachable.
   - For Gateway mode set `FLASHLIGHT_HITCH_MODE=gateway` and `FLASHLIGHT_HITCH_ENDPOINT` to the Gateway HTTPS origin. Omit the seeds. Mount the Gateway CA, a client certificate (for example `hitch://client/issuer`) and its key. Authorize that client for the selected Keyspace on every Gateway and map it to the same coordinator ID. Mount the coordinator key only on the Gateways.
2. With the selected Hitch settings and credentials, run the matching image's `/usr/local/bin/flashlight-init` **once**. Pass the following JSON as `FLASHLIGHT_INDEXES`. The catalog is established at initialization. A failed or uncertain initialization requires inspecting that Keyspace before doing anything else.

```json
[
  {"collection":"flint","name":"by_expiry","fields":[{"path":["expiry_ms"],"type":"int64"}]},
  {"collection":"flint","name":"by_audit_expiry","fields":[{"path":["audit_order"],"type":"int64"}]}
]
```

3. Set `FLASHLIGHT_DATABASES` on every Flashlight server to the same JSON array of registered names. For the default setup use `FLASHLIGHT_DATABASES='["flint"]'`. For the example override use `FLASHLIGHT_DATABASES='["identity-prod"]'`. Configure [mTLS](https://github.com/anaregdesign/flashlight/blob/bbc61faee850b33a4a06c9d82eab8014030e469b/docs/mutual-tls.md) using a server certificate covering the private endpoint name, the Document client CA and an exact URI SAN allowlist such as `FLASHLIGHT_TLS_DOCUMENT_CLIENT_URIS='["spiffe://example.internal/flint"]'`.
4. Give every Flint replica the same logical endpoint, database setting and authorized Document identity. Startup probes both named indexes in the selected database. Verify their definitions separately against the initialization manifest. Every authorized Document client can access **all** databases registered on that endpoint. Use a dedicated endpoint and distinct credentials for separate trust boundaries.

| Flint variable | Value |
| --- | --- |
| `FLINT_FLASHLIGHT_URL` | Private HTTPS origin, for example `https://flashlight.storage.svc:8080` |
| `FLINT_FLASHLIGHT_DATABASE` | Optional single name, matching the initializer and a registered server entry. See [name validation](configuration.md#runtime-settings). |
| `FLINT_FLASHLIGHT_CA_FILE` | PEM trust bundle for that origin |
| `FLINT_FLASHLIGHT_CERT_FILE` | PEM client chain, leaf first, with an authorized URI SAN |
| `FLINT_FLASHLIGHT_KEY_FILE` | Matching private key, separate from issuer TLS and OIDC signing keys |

Flint checks the server name and CA, requires TLS 1.3 and does not follow redirects. Mount keys read-only. Restart clients after replacing their files. For CA rotation, overlap old and new trust until every client has reconnected successfully.

## Changing the storage deployment

Stop writers before changing storage versions. [Hitch Store v0.17.0 beta](https://github.com/anaregdesign/hitch/blob/6fadb94ee237f4192cab05f926e71293a4c4c6d2/README.md) requires a fresh cluster. Retain the source volumes, issuer history and data key. Confirm that the target release accepts the source data and manifest before attempting a restore. Never initialize a populated Keyspace. Keep every Flashlight server on the same storage release, database registration and principal grants. Verify `FLINT_FLASHLIGHT_DATABASE` on all Flint replicas.

Verify the target and its existing records before admitting traffic. Selecting a different database does not migrate data. Follow the [restore procedure](operations.md#backup-and-restore) for a restored copy.

## Upgrade for administration

Retain this catalog. Account, session and mail discovery use `List` with an empty field mask. Audit discovery uses the existing synchronous index. Flint fetches and decrypts only candidates for the selected view. A filtered page may have no results and still have a continuation. See the [bounded read and upgrade contract](admin-storage.md).

Fence legacy writers and reconcile the administrator roster before starting the upgraded issuer. During offline initialization, `/flint-init` counts preexisting administrators in pages before creating the durable `admin-state` guard. A suspended administrator closes setup. A missing or interrupted census cannot open the service. Never erase this marker to repeat setup.

## Data and recovery

- The adapter stores encrypted application bytes in an unpadded base64 field. Opaque record IDs, expiry metadata and version times remain visible to the backend. Keep the data key recoverable separately from the backup.
- `expires` is the exact cleanup deadline or next reconciliation time. `expiry_ms` selects earlier milliseconds for bounded [Worker discovery](worker.md). Permanent records omit both. The worker rereads the current version before processing each candidate. Authentication checks its own exact deadlines even if cleanup is delayed.
- Only audit rows have `audit_order`, the negative expiry in milliseconds. With constant retention the index returns recent events first, using the ID to break ties. Changing retention can change the order relative to event time.
- A single-key `BatchGet` distinguishes a missing document from an unavailable database. A failed version guard on a missing document and a removed database can both return `NOT_FOUND` on `Apply`. In that case a read-only check verifies routing without retrying the write.
- One guarded `Apply` includes all effects and dependencies of a decision. Allow for encryption, base64 and Protobuf overhead in the 256 KiB document limit. Synchronous indexes also count against the expanded Hitch transaction budget. The adapter never divides an oversized batch. A missing receipt after a lost reply is inconclusive. See [atomic changes](external-specification.md#atomic-changes).
- For a [Hitch restore](https://github.com/anaregdesign/flashlight/blob/bbc61faee850b33a4a06c9d82eab8014030e469b/docs/operations.md), fence all writers and stop traffic first. Restore in isolation. Follow [the continuity checks](external-specification.md#failures-and-restore) before binding the same issuer with a new history. A snapshot alone cannot prove continuity of subjects, deletions and revocations. Keep the issuer offline if evidence is incomplete.
