import { expect, test } from "bun:test";

const yaml = async (name: string) => Bun.YAML.parse(await Bun.file(import.meta.dir + "/" + name + ".yaml").text());
const configs = await yaml("config");
const init = await yaml("init");
const [server, issuerService] = await yaml("flint");
const [worker, pushService] = await yaml("worker");
const compose = await yaml("../compose/compose");

function environment(workload) {
  const [container] = workload.spec.template.spec.containers;
  return Object.assign({}, ...container.envFrom.map(ref =>
    configs.find(config => config.metadata.name === ref.configMapRef.name).data
  ));
}

for (const [deployment, service, live] of [
  [server, issuerService, "/livez"], [worker, pushService, "/livez"],
]) {
  test(deployment.metadata.name + " has a private HTTPS Service and per-replica probes", () => {
    const template = deployment.spec.template;
    const [container] = template.spec.containers;
    expect(deployment.spec.replicas).toBeGreaterThan(1);
    expect(deployment.spec.selector.matchLabels).toEqual(template.metadata.labels);
    expect(service.spec.selector).toEqual(template.metadata.labels);
    expect(service.spec.type).toBe("ClusterIP");
    expect(service.spec.ports).toEqual([{ name: "https", port: 443, targetPort: "https" }]);
    expect(container.ports).toEqual([{ name: "https", containerPort: 8443 }, { name: "health", containerPort: 8081 }]);
    const healthConfig = configs.find(c => c.data.FLINT_HEALTH_ADDR);
    expect(healthConfig.immutable).toBe(true);
    expect(healthConfig.metadata.name).toBe("flint-replicas-v4");
    expect(environment(deployment).FLINT_HEALTH_ADDR).toBe(":8081");
    expect(environment(deployment).FLINT_LISTEN).toBe(":8443");
    for (const probe of ["startupProbe", "livenessProbe", "readinessProbe"]) {
      expect(container[probe].httpGet).toEqual({
        scheme: "HTTP", port: "health", path: probe === "readinessProbe" ? "/readyz" : live,
      });
    }
    expect(container.command).toBeUndefined();
    expect(template.spec.initContainers).toBeUndefined();
  });
}

test("initialization is a separate operator Job with no HTTP listener or automatic retry", () => {
  expect(init.kind).toBe("Job");
  expect(init.spec.backoffLimit).toBe(0);
  expect(init.spec.parallelism).toBe(1);
  expect(init.spec.completions).toBe(1);
  expect(init.spec.template.spec.restartPolicy).toBe("Never");
  const [container] = init.spec.template.spec.containers;
  expect(container.command).toEqual(["/flint-init"]);
  expect(container.image).toBe(server.spec.template.spec.containers[0].image);
  expect(container.ports).toBeUndefined();
  expect(environment(init).FLINT_LISTEN).toBeUndefined();
  expect(environment(init).FLINT_AUDIT_TTL).toBe("168h");
});

for (const [workload, secrets] of [
  [init, ["flint-issuer-keys-v2"]],
  [server, ["flint-issuer-keys-v2", "flint-server-keys-v3"]],
  [worker, ["flint-issuer-keys-v2", "flint-worker-keys-v4", "flint-whistle-keys-v3"]],
]) {
  test(workload.metadata.name + " mounts only its own secrets with read-only permissions", () => {
    const pod = workload.spec.template.spec;
    expect(pod.containers).toHaveLength(1);
    const [container] = pod.containers;
    expect(container.args).toBeUndefined();
    expect(pod.automountServiceAccountToken).toBe(false);
    expect(pod.securityContext.runAsNonRoot).toBe(true);
    expect(pod.securityContext.runAsUser).toBe(65532);
    expect(pod.securityContext.fsGroup).toBe(65532);
    expect(container.securityContext.readOnlyRootFilesystem).toBe(true);
    expect(container.securityContext.allowPrivilegeEscalation).toBe(false);
    expect(container.securityContext.capabilities.drop).toEqual(["ALL"]);
    expect(pod.volumes.map(volume => volume.secret.secretName)).toEqual(
      secrets,
    );
    for (const volume of pod.volumes) expect(volume.secret.defaultMode).toBe(0o440);
    expect(container.volumeMounts).toEqual(pod.volumes.map(volume => ({
      name: volume.name, mountPath: "/" + volume.name, readOnly: true,
    })));
    const env = environment(workload);
    expect(env.FLINT_PREVIOUS_HISTORY).toBeUndefined();
    expect(env.FLINT_RESTORE_CHECKPOINT_FILE).toBeUndefined();
    for (const [key, value] of Object.entries(env)) {
      expect(typeof value).toBe("string");
      if (key.endsWith("_FILE")) {
        expect(value).toMatch(/^\/(issuer|keys)\/[-.a-z]+$/);
        expect(container.volumeMounts.some(m => String(value).startsWith(m.mountPath + "/"))).toBe(true);
      }
    }
  });
}

test("the issuer, private Push routes and credentials are separated", () => {
  for (const config of configs) expect(config.immutable).toBe(true);
  const web = environment(server);
  const push = environment(worker);
  for (const [name, value] of Object.entries(environment(init))) {
    expect(web[name]).toBe(value);
    expect(push[name]).toBe(value);
  }
  expect(issuerService.spec.selector).not.toEqual(pushService.spec.selector);
  expect(worker.spec.template.spec.containers[0].image).not.toBe(server.spec.template.spec.containers[0].image);
  expect(web.FLINT_WHISTLE_CERT_FILE).toBe("/keys/whistle-cert.pem");
  expect(web.FLINT_WHISTLE_KEY_FILE).toBe("/keys/whistle-key.pem");
  const pushKeys = worker.spec.template.spec.volumes.find(v => v.name === "credentials").secret;
  expect(pushKeys.items).toEqual(
    ["mail.auth", "mail.notification", "events", "purge"]
      .map(lane => ({key: lane + ".push", path: lane + ".push"})),
  );
  expect(push.FLINT_WHISTLE_CREDENTIAL_DIR).toBe("/credentials");
  expect(push.FLINT_PUSH_AUTH).toBe("bearer");
  expect(push.FLINT_SMTP_PASSWORD_FILE).toBe("/keys/smtp-password");
  for (const env of [environment(init), web]) {
    expect(env.FLINT_WHISTLE_CREDENTIAL_DIR).toBeUndefined();

    expect(env.FLINT_PUSH_AUTH).toBeUndefined();
    expect(env.FLINT_SMTP_PASSWORD_FILE).toBeUndefined();
  }
  for (const env of [environment(init), push]) {
    expect(env.FLINT_OPERATOR_TOKEN_FILE).toBeUndefined();
    expect(env.FLINT_METRICS_TOKEN_FILE).toBeUndefined();
    expect(env.FLINT_WEB_DIR).toBeUndefined();
  }
  for (const env of [push,environment(init)]) {
    expect(env.FLINT_WHISTLE_CERT_FILE).toBeUndefined();
    expect(env.FLINT_WHISTLE_KEY_FILE).toBeUndefined();
  }
  for (const env of [web,push,environment(init)]) {
    expect(env.FLINT_WAKE_TOKEN_FILE).toBeUndefined();
    expect(env.FLINT_WORKER_URL).toBeUndefined();
    expect(env.FLINT_WAKE_CA_FILE).toBeUndefined();
  }
  expect(web.FLINT_METRICS_TOKEN_FILE).toBe("/keys/metrics-token");
  expect(web.FLINT_OPERATOR_TOKEN_FILE).toBe("/keys/operator-token");
  expect(web.FLINT_SIGNUP_PAUSED).toBe("false");
  expect(web.FLINT_SEND_COOLDOWN).toBe("30s");
  const reserved = Number(web.FLINT_RECOVERY_RESERVE);
  expect(reserved).toBeGreaterThan(0);
  expect(reserved).toBeLessThan(Number(web.FLINT_SEND_LIMIT));
});

test("all roles share the Carabiner origin, trust bundle and explicit issuer Namespace", () => {
  for (const workload of [init, server, worker]) {
    const env = environment(workload);
    expect(env.FLINT_CARABINER_URL).toBe("https://carabiner.storage.svc:8080");
    expect(env.FLINT_CARABINER_CA_FILE).toBe("/issuer/carabiner-ca.pem");
    expect(env.FLINT_NAMESPACE).toBe("flint");
    expect(env.FLINT_FLASHLIGHT_CERT_FILE).toBe("/issuer/flashlight-cert.pem");
    expect(env.FLINT_FLASHLIGHT_KEY_FILE).toBe("/issuer/flashlight-key.pem");
    for (const product of ["FLASHLIGHT", "WHISTLE"]) {
      for (const suffix of ["URL", "CA_FILE"]) {
        expect(env[`FLINT_${product}_${suffix}`]).toBeUndefined();
      }
    }
  }
});

test("Compose supplies the required settings and gates both replicas on the initializer", async () => {
  const fixture = await Bun.file(import.meta.dir + "/../../scripts/local.sh").text();
  const common = new Set([
    ...Object.keys(compose["x-flint"].environment),
    ...Array.from(fixture.matchAll(/^(FLINT_[A-Z_]+)=/gm), ([, key]) => key),
  ]);
  common.delete("FLINT_TEST_FLASHLIGHT_NETWORK");
  expect(compose["x-flint"].environment.FLINT_NAMESPACE).toBeNull();
  expect(compose.services["flint-init"].entrypoint).toEqual(["/flint-init"]);
  for (const [role, deployment] of [["flint", server], ["worker", worker]]) {
    const local = compose.services[role];
    expect(local.depends_on["flint-init"].condition).toBe("service_completed_successfully");
    for (const field of ["args", "command", "entrypoint"]) expect(local[field]).toBeUndefined();
    const keys = new Set([...common, ...Object.keys(local.environment)]);
    keys.delete("FLINT_SMTP_CA_FILE");
    const required = new Set(Object.keys(environment(deployment)));
    // The test relay uses a private CA and accepts unauthenticated mail.
    required.delete("FLINT_SMTP_USER");
    required.delete("FLINT_SMTP_PASSWORD_FILE");
    if (role === "flint") expect(keys).toEqual(required);
    for (const name of required) expect(keys.has(name)).toBe(true);
  }
  expect(compose.services.worker.ports).toBeUndefined();
  for (const container of [compose.services.flint, compose.services.mailpit]) {
    expect(container.ports).toHaveLength(1);
    expect(container.ports[0]).toStartWith("127.0.0.1:");
  }
  expect(compose.services.mailpit.environment.MP_SMTP_REQUIRE_STARTTLS).toBe("true");
});
