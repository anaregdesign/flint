export class UnsupportedBrowser extends Error {}

export function supportsPasskeys(enroll: boolean) {
  return window.isSecureContext && typeof window.PublicKeyCredential === "function" &&
    typeof PublicKeyCredential.prototype.toJSON === "function" &&
    (enroll
      ? typeof PublicKeyCredential.parseCreationOptionsFromJSON === "function" && typeof navigator.credentials?.create === "function"
      : typeof PublicKeyCredential.parseRequestOptionsFromJSON === "function" && typeof navigator.credentials?.get === "function");
}

export function checkSupport(enroll: boolean) {
  if (!supportsPasskeys(enroll)) throw new UnsupportedBrowser();
}

// Use the browser's WebAuthn JSON codecs for binary fields and extensions.
export async function passkey(enroll: boolean, options: object, signal: AbortSignal) {
  const credential = enroll
    ? await navigator.credentials.create({
        signal,
        publicKey: PublicKeyCredential.parseCreationOptionsFromJSON(
          options as PublicKeyCredentialCreationOptionsJSON,
        ),
      })
    : await navigator.credentials.get({
        signal,
        publicKey: PublicKeyCredential.parseRequestOptionsFromJSON(
          options as PublicKeyCredentialRequestOptionsJSON,
        ),
      });
  if (!(credential instanceof PublicKeyCredential)) {
    throw new DOMException("No passkey was selected", "NotAllowedError");
  }
  return credential.toJSON();
}
