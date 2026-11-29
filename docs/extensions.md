# Writing a pluxy package

This guide is for people who make packages for pluxy. It explains what a package is and walks you
through making one: a package of themes. The full contract is in [protocol.md](protocol.md), which
this guide links to where it matters.

## What a package is

pluxy core does little on its own. What it can do grows as you install packages, and shrinks again
when you disable or remove them, while core keeps running.

A package is a folder with a manifest, `pluxy-extension.json`, at its top. The manifest names the
package and says what it adds. A package can add:

- a provider: a program core starts, which takes model requests and calls one kind of upstream
  service ([protocol.md](protocol.md) describes the program's side);
- themes: theme files, listed beside the themes you store yourself with `pluxy theme add`.

One package can do both. A package that only adds themes has no program, so installing it starts
no process.

Core installs packages from a registry: an index file that lists each package's releases, each
pinned to its archive's size and SHA-256 digest. `pluxy-pack` builds archives and an index from
package folders.

## The manifest

A theme package's manifest looks like this:

```json
{
  "manifest_version": 2,
  "id": "acme/themes",
  "version": "1.0.0",
  "title": "Acme themes",
  "summary": "A dark theme called Dusk.",
  "contributes": {"themes": ["themes/*.json"]}
}
```

- `manifest_version` is 2, the manifest format that has `contributes`.
- `id` is `publisher/name`, in lower-case letters, digits, `-` and `.`. Pick a publisher name of
  your own.
- `version` is yours to choose. Core installs a release by its exact version.
- `title` and `summary` are what people see in `pluxy ext available` and `pluxy ext list`: a few
  words, and one sentence.
- `contributes` lists what the package adds. `themes` is a list of file patterns inside the folder.

Core checks the manifest before it installs anything, and refuses a key under `contributes` it does
not know, so a misspelled kind is an error, not a package that silently adds nothing. The fields a
manifest may hold, including `requires` (the oldest core the package runs on) and the fields of a
provider, are in [protocol.md](protocol.md#manifest-version-2).

## Settings your program receives

A package with a program can declare settings in its manifest's `config`: a schema of plain fields
(text, whole numbers, numbers, true or false) that the panel shows as a form and that
`PATCH /extensions/{id}/config` changes ([management-api.md](management-api.md)). A program built
with the Go SDK gets their values when it sets `Configure`:

```go
err := sdk.Serve(sdk.Extension{
	ID:       os.Getenv(protocol.EnvExtensionID),
	Version:  "0.3.0",
	Generate: generate,
	Configure: func(ctx context.Context, settings json.RawMessage) error {
		var s struct {
			Threshold int `json:"threshold"`
		}
		if err := json.Unmarshal(settings, &s); err != nil {
			return err
		}
		threshold.Store(int64(s.Threshold))
		return nil
	},
})
```

Core calls `Configure` when it starts the program, before any request, and again with all of the
settings each time someone changes them, while the program keeps running. The object holds each
setting's stored value, or its `default` when none is stored. Values the schema marks `writeOnly`,
such as a key, are in it too: keep them out of what the program prints. When `Configure` returns
an error at the start, core does not use the program; when it returns one later, core restarts the
program. A program that takes settings is not stopped when it has no requests. The protocol side
is in [protocol.md](protocol.md#the-attach-connection).

## Make a theme package

You need a pluxy core you can manage with the `pluxy` command, and a checkout of pluxy's source to
run `pluxy-pack` from.

### 1. Write the package

Make a folder for your packages, with one folder for this package:

```
my-packages/
  acme-themes/
    pluxy-extension.json
    themes/
      dusk.json
```

Put the manifest above in `pluxy-extension.json`. Then write the theme, `themes/dusk.json`:

```json
{
  "theme_version": 0,
  "id": "acme/dusk",
  "name": "Dusk",
  "appearance": "dark",
  "tokens": {"color.accent": "#e0a050", "color.bg": "#1b1712"}
}
```

Core needs each theme file to be one JSON object of at most 256 KiB, named with 1 to 64 characters
from `a-z`, `0-9` and `-`, followed by `.json`. A package holds at most 32 themes. Of the fields
inside, core reads only `name`, which it shows as the theme's name in `pluxy theme list`; the UI
reads the rest, and `next/ui/kit/theme/contract.ts` lists the tokens a theme can set.

The theme's ID in pluxy is the package's ID and the file's name: `acme/themes/dusk`.

### 2. Pack it into a registry

From the `next` folder of the pluxy checkout:

```bash
go run ./cmd/pluxy-pack -dir ~/my-packages -out ~/my-registry
```

`-dir` packs every package folder in `~/my-packages`. A package with no program gets one archive
for every platform, `acme-themes-1.0.0.tar.gz`, and the index, `~/my-registry/bundled/index.json`,
lists it with the kind `theme`. If a pattern matches no file, or a theme file is not a JSON object,
`pluxy-pack` stops and says which.

### 3. Add the registry to core

Add the index to `packages.registries` in core's config file, with its absolute path:

```json
{
  "packages": {
    "registries": [{"name": "mine", "url": "/home/you/my-registry/bundled/index.json"}]
  }
}
```

Core reloads its config when the file changes ([config.md](config.md#reloading)). Check that it
sees the package:

```bash
pluxy ext available
```

The list has `acme/themes` from the registry `mine`, with the title `Acme themes` and the kind
`theme`.

### 4. Install it and use a theme

```bash
pluxy ext install acme/themes
pluxy theme list
pluxy theme set acme/themes/dusk
```

`pluxy ext install` replies `acme/themes 1.0.0 installed: active`. `pluxy theme list` shows
`acme/themes/dusk` with the source `package`, and `pluxy ext list` shows the package with the kinds
`theme (1)`. A package's themes are read only: `pluxy theme remove acme/themes/dusk` is refused.

### 5. Change it

Edit the theme, raise `version` in the manifest to `1.0.1`, and pack again. Core refuses an archive
that changed under a version it already installed, so every change gets a new version. Then
install it again:

```bash
pluxy ext install acme/themes
```

Core switches to the new release while it keeps running.

### 6. Take it away

```bash
pluxy ext disable acme/themes
pluxy ext remove acme/themes
```

Disabling the package takes its themes out of `pluxy theme list`, and `pluxy ext enable` brings
them back. Removing it deletes its files. Either way, when the selected theme was one of the
package's, core clears the selection and the default theme is used.
