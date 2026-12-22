import { useLanguage } from "~/lib/client/usecase/localization";
import { LocalizedDetail } from "../shared/LocalizedDetail";

export function SignInInstructions({ name }: { name?: string }) {
  const { displayName } = useLanguage();
  return (
    <p>
      <LocalizedDetail message="Sign in to {value} with your fingerprint, face, device PIN or security key.">
        <bdi>{name ?? displayName}</bdi>
      </LocalizedDetail>
    </p>
  );
}
