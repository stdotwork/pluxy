import type { ComponentChildren } from "preact";
import { useState } from "preact/hooks";
import { createRefreshHub, RefreshContext } from "../../ui/kit/refresh";
import { RefreshControl } from "../../ui/kit/refreshControl";
import { RefreshNotice } from "../../ui/kit/refreshNotice";

export function RefreshFrame(props: { children: ComponentChildren }) {
  const [hub] = useState(createRefreshHub);
  return (
    <RefreshContext.Provider value={hub}>
      <RefreshControl hub={hub} short={false} />
      <RefreshNotice hub={hub} />
      {props.children}
    </RefreshContext.Provider>
  );
}
