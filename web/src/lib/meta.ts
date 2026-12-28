import { useEffect, useState } from "react";
import { api, type Meta } from "./api";

// useProjectMeta is what the forms need to know about one project: what the
// page already has when that is of the same one, else its own.
export function useProjectMeta(key: string | undefined, have: Meta | null, version = 0): Meta | null {
  const fits = have !== null && (!have.hosted || !key || have.project === key);
  const [own, setOwn] = useState<Meta | null>(null);
  useEffect(() => {
    if (fits || !key) return;
    let live = true;
    api
      .meta(key)
      .then((m) => live && setOwn(m))
      .catch(() => live && setOwn(null)); // the project is gone from view, and so is the item
    return () => {
      live = false;
    };
  }, [fits, key, version]);
  return fits ? have : own?.project === key ? own : null;
}
