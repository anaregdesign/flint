import type { Message } from "./localization";
import { RequestError } from "../infrastructure/api/http";
import { UnsupportedBrowser } from "../infrastructure/browser/passkeys";

export type Feedback = { error?: Message; message?: Message };

export function failure(error: unknown, fallback: Message): Feedback {
  if (error instanceof UnsupportedBrowser) {
    return { error: "Open this page over HTTPS in an up-to-date browser that supports passkeys." };
  }
  if (error instanceof DOMException) {
    if (error.name === "NotAllowedError" || error.name === "AbortError") {
      return { error: "The passkey prompt closed or timed out. Try again and choose a passkey for {service}." };
    }
    if (error.name === "InvalidStateError") {
      return { error: "This device already has that passkey. Choose a different passkey provider." };
    }
  }
  if (error instanceof RequestError) {
    if (error.status === 429) return { error: "Too many attempts. Wait a few minutes and try again." };
    if (error.status >= 500) return { error: "This service is temporarily unavailable. Please try again later." };
  }
  return { error: fallback };
}
