import type { ComponentChildren } from "preact";
import { useState } from "preact/hooks";
import { createRefreshHub, RefreshContext } from "../kit/refresh";
import { RefreshControl } from "../kit/refreshControl";

export function RefreshFrame(props: { children: ComponentChildren }) {
  const [hub] = useState(createRefreshHub);
  return (
    <RefreshContext.Provider value={hub}>
      <RefreshControl hub={hub} short={false} />
      {props.children}
    </RefreshContext.Provider>
  );
}
