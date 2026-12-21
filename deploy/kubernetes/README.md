# Flint on Kubernetes

Use a dedicated namespace, an existing [Flashlight database](../../docs/flashlight.md#provision-an-issuer)
and a [Whistle deployment](../../docs/worker.md). The examples run two Server
replicas and two Worker replicas. Each has a private ClusterIP Service.
[Initialization](init.yaml) is an offline operator Job. **Run it once before
opening traffic.** Applying every manifest in this directory together can
start the Job while another process is writing.

## Prepare the issuer

1. In [config.yaml](config.yaml), set the stable HTTPS issuer, RP name, SMTP
   relay and internal Flashlight and Whistle origins. Choose a fresh random
   history for an empty database and preserve it across restarts. Set
   `FLINT_FLASHLIGHT_DATABASE` only for a registered non-default database.
   Review [limits and settings](../../docs/configuration.md). Keep the shared
   settings consistent for both Deployments.
2. Pin the same Server image digest in [flint.yaml](flint.yaml) and
   [init.yaml](init.yaml). In [worker.yaml](worker.yaml), pin the corresponding
   Worker image digest. The examples use placeholders. Build from the same
   revision or use the matching [published images](../../README.md#container-releases).
3. Create these versioned, immutable Secrets with a secret manager. Mount
   only the listed files. Restrict Secret access and pod creation in the
   namespace. The manifests use read-only volumes and UID/GID 65532.

| Secret | Files |
| --- | --- |
| `flint-issuer-keys-v1` | `flashlight-ca.pem`, `flashlight-cert.pem`, `flashlight-key.pem` for Flashlight mTLS, `clients.json`, `signing-keys.json` and `data-key` |
| `flint-server-keys-v1` | Issuer `tls.crt` and `tls.key`, `operator-token` and `metrics-token` |
| `flint-worker-keys-v1` | Separate Worker `tls.crt` and `tls.key` for its internal DNS name, `smtp-password` and `whistle-ca.pem` |
| `flint-whistle-keys-v1` | Eight distinct bearer files, one `.publish` and one `.push` for each of `reconcile`, `mail`, `events` and `purge` |

Generate independent 32-byte secrets encoded as unpadded base64url for
`data-key`, `operator-token` and `metrics-token`. Store a protected copy of the
data key separately from backups. The example assumes a STARTTLS relay
trusted by the Worker image's system roots. The Worker requires a password
for the configured username.

Configure Whistle with the same per-route credentials and trust the Worker
certificate chain. For each route `NAME`, bind Topic `flint.NAME` to
Subscription `flint.NAME.worker` with a dedicated redrive topic. Push to
`https://flint-worker.<namespace>.svc/push/NAME` with a 20-second timeout.
Set `tick_interval` on `flint.reconcile` only. See the
[local example](../../scripts/local-whistle.sh) for the route layout. Keep
operator credentials outside the Worker.

## Initialize and start

Run the local manifest tests at the repository root. Use the reviewed
manifests and a namespace with the required Secrets for a server-side dry
run. Check cluster admission policies, resource budgets and network rules.

```sh
bun test deploy/kubernetes/manifest.test.ts
cd deploy/kubernetes
kubectl --namespace "$NAMESPACE" apply --dry-run=server \
  -f config.yaml -f init.yaml -f flint.yaml -f worker.yaml
```

For an existing issuer, pause Push reservations, drain in-flight attempts
and stop **all** writers including any old Server and Worker replicas.
Follow the [initialization or restore procedure](../../docs/operations.md) before
running the Job. Reconcile restore evidence in isolation and set the previous
history and optional checkpoint only on the Job.

```sh
kubectl --namespace "$NAMESPACE" apply -f config.yaml
kubectl --namespace "$NAMESPACE" create -f init.yaml
kubectl --namespace "$NAMESPACE" wait --for=condition=complete job/flint-init --timeout=30m
```

Adjust the wait timeout for database size. Verify success before proceeding.
A timeout can leave the Job running. On failure keep writers stopped,
inspect the Job and correct the cause. For an interrupted conversion,
resume with the same target history. Once the new history is reserved,
remove the restore variables before retrying. Use a new Job name for an
explicit rerun and ensure the previous Job has terminated.

```sh
kubectl --namespace "$NAMESPACE" apply -f worker.yaml -f flint.yaml
kubectl --namespace "$NAMESPACE" rollout status deployment/flint-worker
kubectl --namespace "$NAMESPACE" rollout status deployment/flint
```

Check HTTPS Discovery through the public origin and resume Whistle delivery.
For compatible image rollouts and routine scaling, update only the affected
Deployment. Use fresh versioned ConfigMap and Secret names for changes.
Repeat offline initialization for incompatible policy, signing, history or
format changes. Retain verification keys through token expiry.

## Routing and monitoring

- Forward public issuer HTTPS only to `flint` on port 443. Validate the
  certificate against the issuer hostname and preserve the issuer Host.
  Keep `/operator`, `/metrics` and probes private. Sessions need no affinity.
  Check the source IP seen by each pod when sizing issuer-wide limits.
- Allow only Whistle to call Worker Push routes. Restrict egress to required
  services, including Flashlight, Whistle, SMTP, approved relying parties,
  configured external providers and DNS. The Server needs no Whistle or SMTP
  connection.
- Both roles expose `/readyz` for database and policy validation. Server
  liveness uses `/healthz`, Worker liveness uses `/livez`. Verify certificates
  through the actual callers. Monitor the shared mail queue, last SMTP
  observation, pending deliveries and Whistle DLQs separately from Server
  process counters.
