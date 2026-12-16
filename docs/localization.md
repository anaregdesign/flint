# Language selection

[Issue #23](https://github.com/anaregdesign/flint/issues/23) introduced Japanese (`ja`) and English (`en`). [Issue #41](https://github.com/anaregdesign/flint/issues/41) adds Spanish (`es`) and French (`fr`) across the UI and email notifications. The language selector lists each language by its own name.

## Browser and mail

1. An explicit choice writes the same-origin `flint-language` cookie with the exact value `ja`, `en`, `es` or `fr`, `Path=/`, `Secure` and `SameSite=Lax`. Omit `Domain`. Other values are ignored. This cookie is readable by the UI and conveys no authority.
2. Without a valid choice, select the supported primary language tag of the highest-quality valid `Accept-Language` range. Match case-insensitively, so `ja-JP` selects Japanese. Missing quality means 1. Skip malformed ranges, unsupported tags, wildcard and zero quality. Break ties in header order.
3. Use English if no supported range qualifies.

For example, `fr-CA, ja-JP;q=0.7, en;q=0.5` selects French. The regional tag `es-419` selects Spanish. A cookie of `en` takes precedence over that header. A lone `ja;q=0` selects the English fallback.

`GET /api/language` returns the resolved `language` as JSON without requiring a session. The response must not be shared across browsers. If the lookup fails, the UI can still use the explicit cookie, then the browser language list and finally English. Selecting a language updates the current page and the document language without replaying a form, consuming an email link, discarding an in-progress grant or restarting authorization.

Use the same selection rule for the request that queues a message. Keep its language with the message until delivery or expiry, including retries. Translate the subject and explanatory copy. Keep the intended recipient, link, purpose, token and deadline unchanged. A browser opening the link chooses its own display language.

Snapshot the [mail sender](administration.md#mail-settings) when queuing each message. Use the sender name when configured, otherwise the current issuer display name. Format it as the MIME-safe display name in the `From` header. Use the captured sender address for both the header and envelope. A legacy item without a captured address uses the startup sender. A later name change does not alter a queued message or a retry. For a legacy message with no recorded name, use the validated startup value of `FLINT_RP_NAME`. Preserve the service name verbatim in all four languages.

## Registration terms

Use the interface language for the summary, controls and [registration terms](administration.md#registration-terms). Bundle matching Japanese, English, Spanish and French templates based on the Japanese edition, with the current service name. Cover usability, security and important operational email separately from advertising. For a custom publication, show its translation in the selected language when available. Otherwise show the publication's default translation, label the actual language and mark it in the document. Never mix editions or silently fall back to a template on error.

## Presentation boundary

Localize Flint's sign-in, enrollment, setup, recovery, consent, account and administration screens, including help, accessible labels, pending and empty states, notices and human-readable errors. A service error maps to safe, local guidance. Do not echo exception text, server diagnostics or secrets. Browser and authenticator dialogs use their own language settings.

Preserve user-entered data, client names, URLs, identifiers, scope and claim names, machine error codes, protocol messages and audit records. Language selection has no effect on identity, permissions, consent, session lifetime or token contents. In particular, it neither sets nor consults the optional OIDC profile field `locale`. Store no language history. Only the browser completing registration supplies optional [initial profile](external-specification.md#optional-profile) hints, independent of both the cookie and the four supported languages. Keep regional and script subtags. The profile editor can change or remove these values later.
