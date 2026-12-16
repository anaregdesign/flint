import { Outlet } from "react-router";
import { AuthLayout } from "~/components/authentication/AuthLayout";

export default function Authentication() {
  return <AuthLayout><Outlet /></AuthLayout>;
}
