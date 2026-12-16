// Older versions stored optional sign-in suggestions on this origin.
export function clearLegacyLoginEmails() {
  try {
    localStorage.removeItem("flint.loginEmails");
  } catch { /* Blocked storage must not interrupt sign-in. */ }
}
