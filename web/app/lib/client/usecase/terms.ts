import { useEffect, useState } from "react";
import { object, text } from "../infrastructure/api/http";
import { publication, readTerms, updateTerms, type Publication } from "../infrastructure/api/terms";
import { changeFailure } from "./administration";
import type { Feedback } from "./feedback";
import { reauthenticate } from "./settings";

// Fetch independently of the signup form and the one-time fragment loader.
// Language changes, retries and expanding the terms never replay an action.
export function useRegistrationTerms(active: boolean) {
  const [terms, setTerms] = useState<Publication | null>();
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!active) return;
    const controller = new AbortController();
    const { signal } = controller;
    readTerms(signal).then(value => {
      if (!signal.aborted) setTerms(value);
    }).catch(() => {
      if (!signal.aborted) setTerms(null);
    });
    return () => controller.abort();
  }, [active, attempt]);
  return {
    terms,
    retry() {
      setTerms(undefined);
      setAttempt(n => n + 1);
    },
  };
}

export async function saveTerms(request: Request): Promise<Feedback> {
  const form = await request.formData();
  const { signal } = request;
  let change;
  try {
    const version = text(form.get("version"));
    const data = object(JSON.parse(text(form.get("publication"))));
    change = { ...publication(data), version };
  } catch {
    return { error: "Check the selected item and entered values, then try again." };
  }
  try {
    await updateTerms(signal, change, await reauthenticate(signal));
    return { message: "Change saved." };
  } catch (error) {
    return changeFailure(error);
  }
}
