# pluxy docs

## Get started

- [Build from source and connect a coding tool](../README.md#quick-start)
- [Send a first request with curl](first-request.md)
- [Build the desktop app with its own core](../desktop/README.md#the-local-build)
- [Run core with Docker Compose](config.md#containers)
- [Install, update or remove a release](install.md)

## Use pluxy

- [Set up coding tools](cli.md#setup-and-coding-tools) and [manage accounts](cli.md#accounts)
- [Choose models and routes](cli.md#routing-and-models)
- [Check usage](cli.md#usage) and [look up a failed request](cli.md#logs)
- [Link a home and its devices](link.md)
- [Run core as a background service](cli.md#background-service)

## Look up a setting or API

- [Command-line reference](cli.md) lists commands, flags, examples and exit codes.
- [Configuration reference](config.md) covers the config file and environment variables.
- [Management API](management-api.md) lists the routes the CLI, panel and app use.

## Build and contribute

- [Build and test instructions](../AGENTS.md) and [continuous integration](ci.md)
- [Source tree](source.md) and [architecture](architecture.md), including the path of a request and the test fakes
- [Write an extension](extensions.md) and [look up the extension protocol](protocol.md)
- [Update Go extension imports](extensions.md#update-go-extension-imports)
- [Product direction](design/product.md), [design decisions](design/decisions.md) and [how the comparison tests work](design/corpus.md)
