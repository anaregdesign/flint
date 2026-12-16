export class UnsupportedBrowser extends Error {}

export function checkSupport() {
  if (!window.isSecureContext || !window.PublicKeyCredential ||
      !PublicKeyCredential.parseCreationOptionsFromJSON ||
      !PublicKeyCredential.parseRequestOptionsFromJSON || !PublicKeyCredential.prototype.toJSON) {
    throw new UnsupportedBrowser();
  }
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
