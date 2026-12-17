import { expect, test } from "bun:test";

const [config, deployment, service] = Bun.YAML.parse(
  await Bun.file(import.meta.dir + "/flint.yaml").text(),
);
const compose = Bun.YAML.parse(
  await Bun.file(import.meta.dir + "/../compose/compose.yaml").text(),
);
const template = deployment.spec.template;
const pod = template.spec;
const server = pod.containers[0];

test("the Service and probes reach each replica over HTTPS", () => {
  expect(deployment.spec.replicas).toBeGreaterThan(1);
  expect(deployment.spec.selector.matchLabels).toEqual(template.metadata.labels);
  expect(service.spec.selector).toEqual(template.metadata.labels);
  expect(service.spec.type).toBe("ClusterIP");
  expect(service.spec.ports).toEqual([{ name: "https", port: 443, targetPort: "https" }]);
  expect(server.ports).toEqual([{ name: "https", containerPort: 8443 }]);
  expect(config.data.FLINT_LISTEN).toBe(":8443");
  for (const probe of ["startupProbe", "livenessProbe", "readinessProbe"]) {
    expect(server[probe].httpGet).toEqual({
      scheme: "HTTPS",
      port: "https",
      path: probe === "readinessProbe" ? "/readyz" : "/healthz",
    });
  }
});

test("the Deployment reads secrets from a private, read-only volume", () => {
  expect(pod.automountServiceAccountToken).toBe(false);
  expect(pod.securityContext.runAsNonRoot).toBe(true);
  expect(pod.securityContext.runAsUser).toBe(65532);
  expect(server.securityContext.readOnlyRootFilesystem).toBe(true);
  expect(server.securityContext.allowPrivilegeEscalation).toBe(false);
  expect(server.securityContext.capabilities.drop).toEqual(["ALL"]);
  const [volume] = pod.volumes;
  expect(volume.secret.secretName).toBe("flint-secrets-v1");
  expect(volume.secret.defaultMode).toBe(0o440);
  expect(server.volumeMounts).toEqual([{ name: volume.name, mountPath: "/keys", readOnly: true }]);
  expect(server.envFrom).toEqual([{ configMapRef: { name: config.metadata.name } }]);
  expect(config.immutable).toBe(true);
  for (const [name, value] of Object.entries(config.data)) {
    expect(typeof value).toBe("string");
    if (name.endsWith("_FILE")) expect(value).toMatch(/^\/keys\/[-.a-z]+$/);
  }
});

test("monitoring and admission settings are independent", () => {
  for (const env of [config.data, compose.services.flint.environment]) {
    expect(env.FLINT_METRICS_TOKEN_FILE).toBe("/keys/metrics-token");
    expect(env.FLINT_OPERATOR_TOKEN_FILE).toBe("/keys/operator-token");
  }
  expect(config.data.FLINT_SIGNUP_PAUSED).toBe("false");
  expect(config.data.FLINT_SEND_COOLDOWN).toBe("30s");
  const reserved = Number(config.data.FLINT_RECOVERY_RESERVE);
  expect(reserved).toBeGreaterThan(0);
  expect(reserved).toBeLessThan(Number(config.data.FLINT_SEND_LIMIT));
});

test("both examples use the image entry point and supply the same required environment", async () => {
  const local = compose.services.flint;
  for (const container of [server, local]) {
    for (const field of ["args", "command", "entrypoint"]) {
      expect(container[field]).toBeUndefined();
    }
  }
  const env = await Bun.file(import.meta.dir + "/../../scripts/local.sh").text();
  const common = new Set([
    ...Object.keys(local.environment),
    ...Array.from(env.matchAll(/^(FLINT_[A-Z_]+)=/gm), ([, key]) => key),
  ]);
  common.delete("FLINT_TEST_FLASHLIGHT_NETWORK");
  common.delete("FLINT_SMTP_CA_FILE");
  // Forward the host setting when present. Let Flint own the default.
  expect(local.environment.FLINT_FLASHLIGHT_DATABASE).toBeNull();
  common.delete("FLINT_FLASHLIGHT_DATABASE");
  const production = new Set(Object.keys(config.data));
  production.delete("FLINT_SMTP_USER");
  production.delete("FLINT_SMTP_PASSWORD_FILE");
  expect(common).toEqual(production);
  for (const container of [local, compose.services.mailpit]) {
    expect(container.ports).toHaveLength(1);
    expect(container.ports[0]).toStartWith("127.0.0.1:");
  }
  expect(compose.services.mailpit.environment.MP_SMTP_REQUIRE_STARTTLS).toBe("true");
});
