// Namespace's runners report themselves self-hosted. Namespace's docs give the runner name and call profile
// runners ephemeral; the docs don't promise one job per VM.

export type RunnerEnv = Readonly<Record<string, string | undefined>>;

export const DISPOSABLE_RUNNER =
  "a disposable CI runner: GitHub-hosted (GITHUB_ACTIONS=true, RUNNER_ENVIRONMENT=github-hosted), " +
  "or a Namespace runner the workflow names in PLUXY_EPHEMERAL_CI_RUNNER (see native/runner.ts)";

const NAMESPACE_PROFILE_LABEL = /^namespace-profile-[a-z0-9][a-z0-9-]*$/;
const NAMESPACE_RUNNER_NAME = /^nsc-runner-[a-z0-9]{8,}$/;

export function onDisposableRunner(env: RunnerEnv = process.env): boolean {
  if (env.GITHUB_ACTIONS !== "true") return false;
  if (env.RUNNER_ENVIRONMENT === "github-hosted") return true;
  return (
    NAMESPACE_PROFILE_LABEL.test(env.PLUXY_EPHEMERAL_CI_RUNNER ?? "") &&
    NAMESPACE_RUNNER_NAME.test(env.RUNNER_NAME ?? "") &&
    (env.NAMESPACE_GITHUB_RUNTIME ?? "") !== ""
  );
}
