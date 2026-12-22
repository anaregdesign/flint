# Flint on Kubernetes

Use a dedicated Kubernetes namespace and one private [Carabiner origin](../../docs/carabiner.md)
serving the issuer's [Flashlight Namespace](../../docs/flashlight.md#provision-an-issuer)
and [Whistle Topics](../../docs/operations.md#configure-whistle). The examples run two Server
replicas and two Worker replicas. Each has a private ClusterIP Service.
For request-driven scaling see [scale to zero](../../docs/operations.md#scale-to-zero).
[Initialization](init.yaml) is an offline operator Job. **For a new issuer,
run it once before opening traffic.** Applying every manifest in this directory together can
start the Job while another process is writing.

## Prepare the issuer

1. In [config.yaml](config.yaml), set the stable HTTPS issuer, RP name, SMTP
   relay and `FLINT_CARABINER_URL`. Use an HTTPS origin without a path or
   trailing slash. Its certificate must cover the configured DNS name.
   Set `FLINT_NAMESPACE` to the same logical name for both products. For a new
   deployment, dedicate `flashlight.flint` to the issuer and
   `whistle.flint` to the broker. Enable [Flashlight TTL](../../docs/operations.md#configure-carabiner)
   for the `flint` Collection during Namespace initialization. Choose a fresh random history
   only for an empty Namespace and preserve it across restarts.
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
| `flint-issuer-keys-v2` | `carabiner-ca.pem`, `flashlight-cert.pem`, `flashlight-key.pem` for Flashlight mTLS, `clients.json`, `signing-keys.json` and `data-key` |
| `flint-server-keys-v3` | Issuer `tls.crt` and `tls.key`, `operator-token`, `metrics-token`, `whistle-cert.pem` and `whistle-key.pem` for publishing over mTLS |
| `flint-worker-keys-v4` | Separate Worker `tls.crt` and `tls.key` for its internal DNS names and `smtp-password` |
| `flint-whistle-keys-v3` | Four distinct bearer files named `mail.auth.push`, `mail.notification.push`, `events.push` and `purge.push` |

Generate independent 32-byte secrets encoded as unpadded base64url for
`data-key`, `operator-token` and `metrics-token`. Store a protected copy of the
data key separately from backups. The example assumes a STARTTLS relay
trusted by the Worker image's system roots. The Worker requires a password
for the configured username.

Issue distinct Flashlight and Whistle client certificates, each with a single
URI SAN. Grant the Flashlight identity the Document role. Enforce user
authorization in Flint before storage access. Configure the Whistle identity as `publish_client_uri` for
the four source Topics. Only the Server mounts that key. The Job and Server
share the Document identity and the same Carabiner CA as the Worker.
Keep the corresponding product trust roots and caller grants separate.

Configure the Carabiner Whistle worker with the same per-route Push bearer
files and trust the Worker serving certificate chain. For each route `NAME`, bind Topic `flint.NAME` to
Subscription `flint.NAME.worker` with a dedicated redrive topic. Push to
`https://flint-worker.<namespace>.svc/push/NAME` with a 20-second timeout.
Enable `max_continuations: 65535` on each subscription. Preserve
`Whistle-Progress` on requests and HTTP 409 with `Whistle-Continue`
on responses. Configure only command delivery. Never set a broker expiry
for deletion work. Keep operator credentials outside both Flint Deployments.

The [local example](../../scripts/local-whistle.sh) uses the following
Whistle settings. Provision equal partition counts on each source and
its private redrive topic. Each subscription doubles the base delay up to
the cap and enables jitter. Attempts include the initial delivery in each
cycle. A valid Continue uses its separate allowance. A retry holds its partition head, so separating authentication
links from other notifications keeps one queue from blocking the other.

| Route | Partitions per topic | `max_in_flight` | Attempts | Initial delay | Cap |
| --- | ---: | ---: | ---: | ---: | ---: |
| `mail.auth` | 4 | 4 | 6 | 1s | 15s |
| `mail.notification` | 2 | 2 | 8 | 2s | 60s |
| `events` | 2 | 2 | 10 | 5s | 5m |
| `purge` | 2 | 2 | 12 | 5s | 10m |

Size these limits for the relay and downstream services. Monitor Whistle
backlog, retry delays and dead letters per subscription. Redrive eligible
mail and events before their original expiry. Purges have no expiry.
Investigate and redrive failed purges until complete. Never grant Discard
on the purge subscription.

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

On replica replacement, keep the Namespace, Topic names, deployment history,
data key, signing keys and pending work. Apply the same ConfigMap to all roles.
Run initialization once on fresh storage. For disaster recovery, stop all
writers and follow the [restore procedure](../../docs/operations.md#backup-and-restore).
Reconcile restore evidence in isolation and set the previous history and
optional checkpoint only on the Job.

```sh
kubectl --namespace "$NAMESPACE" apply -f config.yaml
kubectl --namespace "$NAMESPACE" create -f init.yaml
kubectl --namespace "$NAMESPACE" wait --for=condition=complete job/flint-init --timeout=30m
```

Adjust the wait timeout for Namespace size. Verify success before proceeding.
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
  Keep `/operator`, `/operator/operation`, `/metrics` and probes private. Sessions need no affinity.
  Check the source IP seen by each pod when sizing issuer-wide limits.
- Allow only the Carabiner Whistle worker to call Worker Push routes.
  Restrict egress to the Carabiner origin, SMTP, approved relying parties,
  configured external providers and DNS as needed. Only the Server needs
  Publish and LookupPublish. Only the Worker needs SMTP access. No workload needs a
  Kubernetes API credential for service discovery.
- Both roles expose [private probes](../../docs/health.md) on HTTP port 8081 only.
  Use `/readyz` for Namespace and policy validation and `/livez` for liveness.
  Permit node probes and restrict other traffic to this port. Keep it out of
  the Services. Create the immutable `flint-replicas-v4` ConfigMap first.
  Roll out each Deployment with its new image and probes together. Keep
  `flint-replicas-v3` for rollback until both rollouts finish. Verify certificates
  through the actual callers. Monitor Whistle backlog,
  retries and dead letters per route, and check the last SMTP observation
  separately from Server process counters.
