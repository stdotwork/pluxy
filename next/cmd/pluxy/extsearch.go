package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/management"
)

var availableHeader = []string{"REGISTRY", "PACKAGE", "TITLE", "KIND", "TRUST", "VERSIONS"}

func availableRow(registry string, p management.RegistryPackage) []string {
	var versions []string
	for _, rel := range p.Releases {
		v := rel.Version
		if rel.Revoked != "" {
			v += " (revoked: " + rel.Revoked + ")"
		}
		versions = append(versions, v)
	}
	return []string{registry, p.ID, dash(p.Title), dash(p.Kind), tierText(p.Tier, p.Signer), strings.Join(versions, ", ")}
}

func searchMatches(p management.RegistryPackage, words []string, kind string) bool {
	if kind != "" && p.Kind != kind && !slices.Contains(p.Kinds, kind) {
		return false
	}
	publisher, _, _ := strings.Cut(p.ID, "/")
	fields := strings.ToLower(strings.Join([]string{p.ID, publisher, p.Title, p.Summary}, "\n"))
	for _, w := range words {
		if !strings.Contains(fields, strings.ToLower(w)) {
			return false
		}
	}
	return true
}

func searchRegistries(r management.RegistriesReply, words []string, kind string) management.RegistriesReply {
	out := management.RegistriesReply{Registries: []management.Registry{}}
	for _, reg := range r.Registries {
		found := reg
		found.Packages = nil
		for _, p := range reg.Packages {
			if searchMatches(p, words, kind) {
				found.Packages = append(found.Packages, p)
			}
		}
		if len(found.Packages) > 0 || reg.Error != "" {
			out.Registries = append(out.Registries, found)
		}
	}
	return out
}

func runExtSearch(x *invocation) error {
	words := slices.DeleteFunc(slices.Clone(x.args), func(w string) bool { return strings.TrimSpace(w) == "" })
	if len(words) == 0 {
		return usageError{"give at least one word to search for"}
	}
	var all management.RegistriesReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/registries", nil, nil, &all); err != nil {
		return err
	}
	if len(all.Registries) == 0 {
		return notFoundError{"no registry is configured, so there is nothing to search; pluxy ext available says how to add one"}
	}
	found := searchRegistries(all, words, x.opts.kind)
	matched := 0
	for _, reg := range found.Registries {
		matched += len(reg.Packages)
		if reg.Error != "" && !x.json {
			x.eprintf("pluxy: registry %s could not be read, so it was not searched: %s\n", x.errCell(reg.Name), x.errCell(reg.Error))
		}
	}
	if matched == 0 {
		what := strings.Join(words, " ")
		if x.opts.kind != "" {
			return notFoundError{fmt.Sprintf("no %s package in the configured registries matches %q", x.opts.kind, what)}
		}
		return notFoundError{fmt.Sprintf("no package in the configured registries matches %q", what)}
	}
	if x.json {
		b, err := json.Marshal(found)
		if err != nil {
			return err
		}
		return x.writeBody(b)
	}
	rows := [][]string{availableHeader}
	for _, reg := range found.Registries {
		for _, p := range reg.Packages {
			rows = append(rows, availableRow(reg.Name, p))
		}
	}
	x.table(rows)
	return nil
}

func runExtAvailable(x *invocation) error {
	var r management.RegistriesReply
	return x.call(http.MethodGet, "/registries", nil, nil, &r, func() {
		if len(r.Registries) == 0 {
			x.printf("This build has no extension registry.\nFrom next/ in the source tree, run: go run ./cmd/pluxy-pack -out <dir>\nThen put the bundled folder beside pluxy, or start core with -bundled <dir>/bundled/index.json.\n")
			return
		}
		rows := [][]string{availableHeader}
		for _, reg := range r.Registries {
			if reg.Error != "" {
				rows = append(rows, []string{reg.Name, "-", "-", "-", "-", "error: " + reg.Error})
			}
			for _, p := range reg.Packages {
				rows = append(rows, availableRow(reg.Name, p))
			}
		}
		x.table(rows)
	})
}
