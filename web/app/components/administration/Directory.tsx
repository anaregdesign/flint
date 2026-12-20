import { Form, Link } from "react-router";
import { ArrowUpRight, Search } from "lucide-react";
import { Submit } from "~/components/shared/Submit";
import { useLanguage } from "~/lib/client/usecase/localization";
import { staffLabel } from "~/lib/client/usecase/accessText";
import type { directory } from "~/lib/client/usecase/administration";
import { Pager } from "../shared/Pager";

type Props = { data: Awaited<ReturnType<typeof directory>>; administrators?: boolean };

export function Directory({ data, administrators }: Props) {
  const { t, pageTitle, language } = useLanguage();
  const title = t(administrators ? "Administrators" : "Users");
  return (
    <>
      <title>{pageTitle(title)}</title>
      <h1>{title}</h1>
      {administrators && <p>{t("Only an operator can verify administrator recovery.")}</p>}
      <Form method="post" className="admin-filters" autoComplete="off">
        <label className="long">{t("Exact email address or account ID")}
          <input name="q" type="search" defaultValue={data.filters.q} />
        </label>
        <label>{t("Status")}
          <select name="status" defaultValue={data.filters.status}>
            <option value="">{t("All statuses")}</option>
            <option value="active">{t("Active")}</option>
            <option value="suspended">{t("Suspended")}</option>
          </select>
        </label>
        {!administrators && <label>{t("Role")}
          <select name="role" defaultValue={data.filters.role}>
            <option value="">{t("All roles")}</option>
            <option value="user">{t("User")}</option>
            <option value="admin">{t("Administrator")}</option>
          </select>
        </label>}
        <Submit pending="Loading…"><Search size={17} />{t("Search")}</Submit>
      </Form>
      {!data.items.length && <p>{t("No matching records on this page.")}</p>}
      <div>{data.items.map(user =>
        <Link key={user.id} className="admin-row" to={"/admin/users/" + encodeURIComponent(user.id)}>
          <div className="long"><bdi>{user.email}</bdi><code>{user.id}</code></div>
          <small>{t(user.admin ? "Administrator" : "User")}{user.staff && <> · {staffLabel(user.staff, language)}</>}</small>
          <span className={user.active ? "good" : "danger"}>{t(user.active ? "Active" : "Suspended")}</span>
          <ArrowUpRight size={18} />
        </Link>)}</div>
      <Pager cursor={data.cursor} first={data.first} filters={data.filters} />
    </>
  );
}
