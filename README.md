# Flint

Flint is a self-hosted OpenID Connect Provider for server-side Web applications. A blog and a social network can share sign-in and a pairwise subject within one approved sector. Clients in other sectors see independent identifiers. Each issuer controls its own accounts, passkeys and keys.

**Project status** · The external contract, Lean model and Go session configuration loader are available. The OIDC server, Web UI and container image are planned.

Development stays local for now. [Local development and production](docs/architecture.md#local-development-and-production) shows how the Web UI and server share one origin. `id.anareg.design` is the preferred production candidate for Anareg, pending confirmation.

## Start here

- [External specification](docs/external-specification.md) covers registration, recovery, minimum user data, OIDC and Flashlight.
- [Architecture](docs/architecture.md) explains where code belongs and how replicas share state.
- [Configuration](docs/configuration.md) describes environment variables and startup errors. Flint takes no arguments.
- [Verification](docs/verification.md) maps requirements to Lean proofs and identifies remaining integration tests.

## Local checks

Run from the repository root with the Go version in [go.mod](server/go.mod) and Elan for the [pinned Lean version](formal/lean-toolchain).

```sh
(cd server && go mod tidy -diff && go vet ./... && go test -race ./... && go build ./...)
(cd formal && lake build && lake env lean -DwarningAsError=true Verify.lean && lake env leanchecker -v Flint)
```
