import { Link } from "react-router";

export function Brand() {
  return (
    <Link to="/" className="brand" aria-label="Flint home">
      <img alt="" width="37" height="37" src="/favicon.svg" />
      Flint
    </Link>
  );
}
