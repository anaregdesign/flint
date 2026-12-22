import { replace } from "react-router";
import type { Message } from "./localization";
import { RequestError } from "../infrastructure/api/http";
import { UnsupportedBrowser } from "../infrastructure/browser/passkeys";

export type Feedback = { error?: Message; message?: Message; pending?: boolean };

export function isPending(error: unknown) {
  return error instanceof RequestError && error.status === 202;
}

export function failure(error: unknown, fallback: Message): Feedback {
  if (isPending(error)) return { pending: true };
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

export function changeFailure(error: unknown): Feedback {
  if (error instanceof RequestError) {
    switch (error.status) {
      case 401: throw replace("/login");
      case 403: return { error: "This operation isn’t allowed for the current account." };
      case 400: return { error: "Check the selected item and entered values, then try again." };
      case 409: return { error: "This change conflicts with the current state. Refresh the page before trying again." };
    }
    // The server may have committed before the client lost the response.
    if (error.status >= 500) return { error: "We couldn’t confirm this change. Check the current state before trying again." };
  }
  return failure(error, "We couldn’t confirm this change. Check the current state before trying again.");
}
