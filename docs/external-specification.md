# Flint External Specification

Flint is a lightweight, self-hosted OpenID Connect (OIDC) Provider. It lets users create their own accounts and use them to sign in to connected web applications. Flint is the project name. The user-facing service name will be chosen before public launch.

These policies define the initial product baseline. They may be revised as implementation, interoperability testing, and operational experience clarify the requirements.

## Scope and Responsibilities

- Flint manages account registration, authentication, account recovery, Flint sessions, OIDC client registration, and token issuance.
- Each connected application chooses which identity providers to offer, how to present and order them, and what authenticated users can access. Lantern is a leading use case. Applications connect to Flint through standard OIDC.
- One logical Flint instance exposes one issuer URL and serves multiple OIDC clients. Each client has its own client ID, registered redirect URIs, and allowed scopes.
- The initial client profile is a web application that handles OIDC on its server.

## Registration and Passkeys

- Users can sign up through the web without an invitation. Flint sends a confirmation link to the email address the user enters. Opening the link displays a page. An explicit action on that page consumes the confirmation token.
- Flint activates the account once the user has confirmed the email address and enrolled their first passkey. Ordinary sign-in in the initial release requires a passkey. Password authentication is disabled by default.
- Users can enroll multiple passkeys. Adding or removing a passkey requires reauthentication.
- Each issuer permits one active account per verified email address. The signup and recovery request screens return a generic response. Users with an expired or already used link can submit a new request.
- Flint issues separate, time-limited, single-use links for email confirmation and account recovery. Sending, resending, and verifying links are rate-limited. Link lifetimes and resend intervals will be set before public launch.

## Account Recovery and Lifecycle

- A user who loses access to every passkey can request a recovery link at their registered, verified email address. The recovery flow authorizes enrollment of a replacement passkey. Once enrollment succeeds, Flint revokes the old passkeys, existing Flint sessions, and outstanding UserInfo access tokens, then notifies the user. The user signs in with the replacement passkey and retains the same account and existing subject identifiers.
- Changing the account email address requires passkey reauthentication and verification of the new address. Flint sends a notification to the old address.
- The initial recovery policy for ordinary accounts assumes access to the verified mailbox or to an enrolled passkey. Administrator recovery requires a method independent of email.
- Users can request account deletion through an operator in the initial release. Registering again with the same email address after deletion creates a new account with new subject identifiers. Subjects are never reassigned.

## Application-Initiated Flows and Sessions

- When registration or recovery starts from an application, Flint resumes the original OIDC transaction if it is still valid and returns the user to the registered redirect URI. If the user opens the email on a different browser or device, they can act on it there and resume sign-in in the original browser or start a new sign-in. Direct signup at Flint ends on a completion page.
- An active Flint session in the same browser can be reused for single sign-on (SSO) across approved clients, subject to each client's request and disclosure policy. Flint sessions have an idle timeout and a maximum lifetime. Flint honors OIDC reauthentication requests such as `prompt=login` and `max_age`. A silent request with `prompt=none` receives a standard OIDC error when user interaction is required. [OpenID Connect Core](https://openid.net/specs/openid-connect-core-1_0.html)
- Signing out of an application and signing out of Flint are distinct actions. Each application manages its own sessions. If connected applications require coordinated session termination, Flint will use OIDC Back-Channel Logout. [OIDC Back-Channel Logout](https://openid.net/specs/openid-connect-backchannel-1_0.html)

## OIDC Interoperability

- Operators approve and preregister clients. General third-party onboarding can be introduced once client review and disclosure policies are in place.
- The initial profile provides Discovery, the Authorization Endpoint, the Authorization Code Flow with PKCE `S256`, the Token Endpoint, JWKS, and UserInfo. Flint requires redirect URIs to match the registered values exactly and permits each authorization code to be redeemed once. Clients use Discovery metadata and JWKS to validate ID token signatures, issuer, audience, and validity as specified by OIDC. [OpenID Connect Core](https://openid.net/specs/openid-connect-core-1_0.html) · [OpenID Connect Discovery](https://openid.net/specs/openid-connect-discovery-1_0.html) · [OAuth 2.0 Security BCP](https://www.rfc-editor.org/rfc/rfc9700.html)
- The preferred client authentication method is `private_key_jwt`. Flint provides `client_secret_basic` when needed for interoperability with an initial client. [OAuth 2.0 Security BCP §2.5](https://www.rfc-editor.org/rfc/rfc9700.html#section-2.5)
- The initial release issues pairwise subject identifiers. A user has a stable `sub` within a sector and a different `sub` in each other sector. The default sector is the host of the registered redirect URI. Clients that require subject separation use different sectors. Applications identify users by the combination of `iss` and `sub`. [OpenID Connect Core §§5.7 and 8](https://openid.net/specs/openid-connect-core-1_0.html#SubjectIDTypes)
- The baseline scope is `openid`. Flint discloses email addresses or display names only to clients with an approved use for those claims. Operators must consider that a common email address lets clients correlate identities across sectors. Disclosing personal information to third-party applications requires user consent. [OpenID Connect Core §3.1.2.4](https://openid.net/specs/openid-connect-core-1_0.html#Authz)
- Flint issues signed ID tokens and short-lived access tokens for UserInfo. Account suspension or recovery invalidates existing Flint sessions and UserInfo access tokens. API access tokens, refresh tokens, and revocation or introspection endpoints may be added when a client has a concrete need. [OpenID Connect Core](https://openid.net/specs/openid-connect-core-1_0.html) · [OAuth 2.0 Security BCP §4.14](https://www.rfc-editor.org/rfc/rfc9700.html#section-4.14)

## Deployment and Operator Capabilities

- Production deployments use HTTPS. The production issuer URL and WebAuthn RP ID are set before real users enroll. The supported browser list is based on end-to-end verification of signup, sign-in, and recovery in representative desktop and mobile browsers. [OpenID Connect Discovery](https://openid.net/specs/openid-connect-discovery-1_0.html#ProviderMetadata) · [WebAuthn RP ID](https://www.w3.org/TR/webauthn-3/#relying-party-identifier)
- Operators can set up the initial administrator, register or disable clients, suspend or reinstate accounts, rotate signing keys, and review audit events. Audit events cover registration and recovery, account changes, client settings, and key changes. During routine key rotation, previously issued ID tokens remain verifiable for their remaining lifetimes. [OIDC signing key rotation](https://openid.net/specs/openid-connect-core-1_0.html#RotateSigKeys)
- Multiple authentication servers can serve the same issuer URL. With one authentication server unavailable, users can start new sign-ins and continue in-progress authentication on another server. Concurrent attempts to redeem the same authorization code or confirmation or recovery token succeed at most once.
- During a mail delivery outage, existing users can continue to sign in with passkeys. Signup and recovery provide instructions for retrying. End-to-end recovery time and acceptable data loss targets are set as part of production operation.

## Initial Release Acceptance

- A user can register on the web, sign in to a standard OIDC web client, and recover access to the same account by email after losing access to their passkeys.
- In a two-server deployment, sign-in can continue after the server that began it stops. When both servers receive the same valid authorization code, only one exchange succeeds.

## Internal Constraints

- Implement the server in Go.
- Keep external dependencies to the minimum needed.
- Use [Flashlight](https://github.com/anaregdesign/flashlight) as the persistent backend through its Go SDK. Flashlight runs as a separate service and owns its storage engine. Keep Tarp outside Flint's Go dependency graph. [Backend requirements](https://github.com/anaregdesign/flint/issues/1)
- Use the designated Web application skill when implementing the Web UI. Use Bun and follow the specified architecture. [react-router-clean-architecture](https://github.com/anaregdesign/react-router-clean-architecture)
