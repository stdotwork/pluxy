export interface AccountFacts {
  provider: string;
  hasQuota: boolean;
}

const NEEDS_QUOTA = new Set(["quota-history"]);

const ONE_PROVIDER: Readonly<Record<string, string>> = { "cache-keeper": "claude" };

const own = (id: string) => id.slice(id.lastIndexOf("/") + 1);

export function suggestionFits(account: AccountFacts): (packageId: string) => boolean {
  return (packageId) => {
    const id = own(packageId);
    if (NEEDS_QUOTA.has(id) && !account.hasQuota) return false;
    const only = ONE_PROVIDER[id];
    return only === undefined || only === account.provider;
  };
}
