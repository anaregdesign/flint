# Working on Flint

- Track work in a GitHub Issue and link it from the pull request targeting `main`. Check existing issues and open pull requests for overlap.
- Follow the [architecture](docs/architecture.md). Add directories when their first implementation needs them. Keep Go tests beside the code they cover.
- Read runtime tuning only from the environment in `server/internal/config`. Reject every application argument. Keep [configuration](docs/configuration.md) and validation tests aligned.
- Keep identity rules independent of HTTP and the Flashlight SDK. Preserve the [atomic persistence contract](docs/external-specification.md#atomic-changes).
- When a contract changes, review the external specification, Lean model and [verification record](docs/verification.md) together before updating the reviewed specification hash.
- Run the relevant [local checks](README.md#local-checks) before submitting changes.
