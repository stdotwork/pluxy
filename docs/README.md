# pluxy documentation

## Using pluxy

New to pluxy? Start with the [quick start](../README.md#quick-start).

- [Install, update and uninstall](user/install.md)
- [The desktop app](user/desktop-app.md)
- [Send a first request with curl](user/first-request.md)
- [Connect coding tools](user/coding-tools.md)
- [Accounts and sign-ins](user/accounts.md)
- [Routing, fallback chains and session pins](user/routing.md)
- [Usage, quota and failed requests](user/usage.md)
- [Run core as a background service](user/background-service.md)
- [Run core in a container](user/containers.md)
- [Reach pluxy from other computers](user/remote-access.md)
- [Settings in the panel and the app](user/settings.md)
- [Link a home and its devices](user/devices.md)
- [Install and manage extensions](user/extensions.md)
- [Switch from CLIProxyAPI](user/switching-from-cliproxyapi.md)

## Reference

- [Command line](reference/cli.md): getting help, shared flags, exit codes and an index of commands
- [Configuration](reference/config.md): the config file and environment variables
- [Client API](reference/client-api.md): the endpoints coding tools call, reply headers and errors
- [Management API](reference/management-api.md): the HTTP API the CLI, panel and app use
- [Package format](reference/packages.md): the manifest, themes, rules, UI pieces and registries
- [Extension protocol](reference/protocol.md): the wire protocol between core and extensions

## Building extensions

- [Write an extension](develop/extensions.md)

## Working on pluxy

Start with [CONTRIBUTING.md](../CONTRIBUTING.md).

- [Architecture](internals/architecture.md): the components, the path of a request, tests and fakes
- [Routing](internals/routing.md), [security](internals/security.md),
  [coding-tool setup](internals/coding-tools.md) and [home and device link](internals/home-link.md)
- [The differential corpus](internals/corpus.md)
- [Continuous integration](operations/ci.md) and [releases](operations/release.md)
- READMEs: [Go SDK](../sdk/README.md), [UI kit and web panel](../ui/README.md),
  [desktop app](../desktop/README.md) and [coding-tool add-ons](../coding-tools/README.md)
