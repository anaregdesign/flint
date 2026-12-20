# Replicated Flint on Kubernetes

[flint.yaml](flint.yaml) supplies a ConfigMap, a two-replica Deployment and a private ClusterIP Service. Replace the example image with a [Flint release](../../README.md#container-releases) pinned by its multi-platform index digest (`ghcr.io/anaregdesign/flint@sha256:<digest>`) or a digest from your own build. The manifest assumes a dedicated namespace and an existing [Flashlight deployment](../../docs/flashlight.md#provision-an-issuer).

Use Flashlight Server v0.12.0 and Hitch Store v0.17.0. Configure the Hitch connection and credentials on the [Flashlight side](../../docs/flashlight.md#provision-an-issuer). Review the [upgrade notes](../../docs/operations.md#upgrade-to-v060) before changing replicas. The [local integration fixture](../../scripts/flashlight-test.sh) records the tested backend image digests.

## Prepare the issuer

1. Choose the stable HTTPS issuer, RP name and a fresh high-entropy `FLINT_HISTORY` for this database. Keep that history across restarts. Leave `FLINT_FLASHLIGHT_DATABASE` unset for the default `flint` database. To select a different registered database, set that variable in the shared ConfigMap before deployment. Replace all example origins and SMTP settings. Review the [runtime policy](../../docs/configuration.md), resource budgets, network policy and retention intervals before rollout.
2. Create a versioned [Secret](https://kubernetes.io/docs/concepts/configuration/secret/#immutable-secrets) named `flint-secrets-v1` in the same namespace using your secret manager. Keep all credentials outside the manifest. Use exactly the file keys below. Restrict access to the Secret and to pod creation.
3. Run the checks below. After the server-side dry run passes, apply your reviewed manifest in the intended namespace and wait for both replicas to become ready. Confirm HTTPS Discovery through the public origin before enrolling users.

| Secret keys | Contents |
| --- | --- |
| `tls.crt`, `tls.key` | PEM certificate chain for the issuer hostname and matching private key |
| `flashlight-ca.pem`, `flashlight-cert.pem`, `flashlight-key.pem` | Flashlight server CA, authorized Document client chain and matching key |
| `clients.json`, `signing-keys.json` | Approved client registrations and OIDC signing keys per [configuration](../../docs/configuration.md) |
| `data-key`, `operator-token`, `metrics-token` | Three independently generated 32-byte secrets, each encoded as unpadded base64url |
| `smtp-password` | Password for `FLINT_SMTP_USER`. The example requires a STARTTLS relay trusted by the image's system roots |

```sh
bun test deploy/kubernetes/manifest.test.ts
kubectl --namespace "$NAMESPACE" apply --dry-run=server -f "$REVIEWED_MANIFEST"
```

The local checks cover wiring, pod permissions, probes and consistency with the Compose example. Run the dry run against your own cluster to check its API schema and admission policies.

## Route traffic and roll out changes

- Forward HTTPS from the trusted gateway to Service port 443. Validate the backend certificate against the issuer name and preserve the issuer `Host`. Keep `/operator`, `/metrics` and the probes off the public route. Restrict backend access to intended callers. Permit egress to DNS, Flashlight and the mail relay. Sessions need no affinity.
- Supply the collector with `metrics-token` only. Issue a private operator credential separately. Choose the [two mail budgets](../../docs/configuration.md#mail-admission) for the entire issuer. Drain every replica and worker before the [v0.7.0 upgrade](../../docs/operations.md#upgrade-to-v070).
- Check which peer address reaches the pods. Flint counts requests by the connection's source IP. A gateway that originates every connection can share one budget across many users. Enforce client limits at the trusted edge and size the backend limit for the observed traffic.
- Readiness checks the database binding. Startup and liveness use `/healthz` to avoid restarting every pod during a backend outage. The probes are availability checks. Verify the certificate separately through the actual gateway.
- Use new versioned ConfigMap and Secret names for changes. Roll image-only changes with compatible state. For incompatible registration, signing or policy changes, drain traffic and coordinate all replicas to prevent mixed decisions. Retain old verification keys through token expiry. Preserve the data key independently of the database.
- A [restore](../../docs/external-specification.md#failures-and-restore) requires isolated reconciliation and a fresh history. Keep `FLINT_PREVIOUS_HISTORY` out of normal deployments.
