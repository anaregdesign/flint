# Flashlight storage

Flint uses the Go Document SDK. Each issuer owns a dedicated Flashlight Keyspace and a single collection, `flint`. Flashlight serves the API and updates the synchronous indexes. Hitch Stores hold the replicated data. Keep the server, SDK and Protobuf at Flashlight v0.9.0 and Hitch Store at v0.16.0 for this [persistence contract](external-specification.md#flashlight-persistence-contract). Revalidate before upgrading any component.

## Disposable development cluster

Run from the repository root with Bash, a local Docker daemon on a Unix socket, OpenSSL with `req -addext`, curl and the [server Go toolchain](../server/go.mod). The [fixture](../scripts/flashlight-test.sh) pins the multi-platform server images by digest. First use requires access to GHCR.

```sh
scripts/flashlight-test.sh
```

This starts three Hitch Stores on an isolated Docker network, initializes an empty Keyspace once, starts two Flashlight servers and waits for authenticated readiness on both. The Go integration tests use different servers for concurrent decisions. Normal `go test` skips live tests outside the fixture. The fixture removes its containers, anonymous volumes, network and temporary credentials on exit.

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

Host processes inherit the four `FLINT_FLASHLIGHT_*` settings below and a second loopback endpoint in `FLINT_TEST_FLASHLIGHT_PEER_URL`. For a Docker client, join `FLINT_TEST_FLASHLIGHT_NETWORK`, use `FLINT_TEST_FLASHLIGHT_INTERNAL_URL` and mount `FLINT_TEST_FLASHLIGHT_TLS_DIR` read-only. It contains `ca.pem`, `cert.pem` and `key.pem`. The [local Compose setup](../deploy/compose/README.md) does this for Flint. Stop custom containers before the command exits. Use synthetic accounts only. Fixture credentials and storage are disposable.

## Provision an issuer

1. Provision a private Hitch cluster and reserve a fresh empty Keyspace. Configure `FLASHLIGHT_HITCH_KEYSPACE`, `FLASHLIGHT_HITCH_SEEDS`, the Store CA and the coordinator certificate and key on the Flashlight side as in the [Flashlight service setup](https://github.com/anaregdesign/flashlight/blob/59ccc98e67236cdaeeadacac8fa593115dbbc351/docs/service-client-release.md).
2. With these settings and the coordinator files mounted, run the matching image's `/usr/local/bin/flashlight-init` **once**. Pass the following JSON as `FLASHLIGHT_INDEXES`. The catalog is established at initialization. A failed or uncertain initialization requires inspecting that Keyspace before doing anything else.

```json
[
  {"collection":"flint","name":"by_expiry","fields":[{"path":["expiry_ms"],"type":"int64"}]},
  {"collection":"flint","name":"by_audit_expiry","fields":[{"path":["audit_order"],"type":"int64"}]}
]
```

3. Start each Flashlight server against this Keyspace. Configure [mTLS](https://github.com/anaregdesign/flashlight/blob/59ccc98e67236cdaeeadacac8fa593115dbbc351/docs/mutual-tls.md) using a server certificate covering the private endpoint name, the Document client CA and an exact URI SAN allowlist such as `FLASHLIGHT_TLS_DOCUMENT_CLIENT_URIS='["spiffe://example.internal/flint"]'`. Keep the Hitch coordinator key exclusively on the Flashlight side.
4. Give every Flint replica the same logical endpoint and a Document client identity. Startup probes both named indexes. Verify their definitions separately against the initialization manifest. The SDK cannot select a different Keyspace or inspect the catalog.

| Flint variable | Value |
| --- | --- |
| `FLINT_FLASHLIGHT_URL` | Private HTTPS origin, for example `https://flashlight.storage.svc:8080` |
| `FLINT_FLASHLIGHT_CA_FILE` | PEM trust bundle for that origin |
| `FLINT_FLASHLIGHT_CERT_FILE` | PEM client chain, leaf first, with an authorized URI SAN |
| `FLINT_FLASHLIGHT_KEY_FILE` | Matching private key, separate from issuer TLS and OIDC signing keys |

Flint checks the server name and CA, requires TLS 1.3 and does not follow redirects. Mount keys read-only. Restart clients after replacing their files. For CA rotation, overlap old and new trust until every client has reconnected successfully.

## Upgrade for administration

Retain this catalog. Account, session and mail discovery use `List` with an empty field mask. Audit discovery uses the existing synchronous index. Flint fetches and decrypts only candidates for the selected view. A filtered page may have no results and still have a continuation. See the [bounded read and upgrade contract](admin-storage.md).

Fence legacy writers and reconcile the administrator roster before starting the upgraded issuer. On first startup, Flint counts preexisting administrators in pages before creating the durable `admin-state` guard. A suspended administrator closes setup. A missing or interrupted census cannot open the service. Never erase this marker to repeat setup.

## Data and recovery

- The adapter stores encrypted application bytes in an unpadded base64 field. Opaque record IDs, expiry metadata and version times remain visible to the backend. Keep the data key recoverable separately from the backup.
- `expires` is the exact cleanup or next work deadline. `expiry_ms` selects earlier milliseconds for bounded sweeps. Permanent records omit both. The worker rereads the current version before processing each candidate. Authentication checks its own exact deadlines even if cleanup is delayed.
- Only audit rows have `audit_order`, the negative expiry in milliseconds. With constant retention the index returns recent events first, using the ID to break ties. Changing retention can change the order relative to event time.
- One guarded `Apply` includes all effects and dependencies of a decision. Allow for encryption, base64 and Protobuf overhead in the 256 KiB document limit. Synchronous indexes also count against the expanded Hitch transaction budget. The adapter never divides an oversized batch. A missing receipt after a lost reply is inconclusive. See [atomic changes](external-specification.md#atomic-changes).
- For a [Hitch restore](https://github.com/anaregdesign/flashlight/blob/59ccc98e67236cdaeeadacac8fa593115dbbc351/docs/operations.md), fence all writers and stop traffic first. Restore in isolation. Follow [the continuity checks](external-specification.md#failures-and-restore) before binding the same issuer with a new history. A snapshot alone cannot prove continuity of subjects, deletions and revocations. Keep the issuer offline if evidence is incomplete.
