package conformance

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

var payloadChannelName = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

func declarationsError(info protocol.Info) error {
	if info.ProtocolMinor < protocol.DeclaresMinor {
		return nil
	}
	if c := info.PayloadChannel; c != "" && !payloadChannelName.MatchString(c) {
		return fmt.Errorf("describe says payload_channel %q; want a lower-case identifier (a-z, 0-9, - and _, starting with a letter)", c)
	}
	if c := info.Catalogue; c != nil {
		if slices.Contains(c.Providers, "") {
			return errors.New("describe's catalogue lists a provider with an empty key")
		}
		if c.Any && len(c.Providers) > 0 {
			return errors.New("describe's catalogue sets both any and providers")
		}
		for i, w := range c.When {
			if w.Setting == "" || len(w.Providers) == 0 {
				return fmt.Errorf("describe's catalogue when entry %d lacks its setting or its providers: %s", i, jsonString(w))
			}
			if slices.Contains(w.Providers, "") {
				return fmt.Errorf("describe's catalogue when entry %d lists a provider with an empty key", i)
			}
		}
	}
	for name, list := range map[string][]string{"model_lists": info.ModelLists, "endpoint_formats": info.EndpointFormats, "key_endpoint_formats": info.KeyEndpointFormats} {
		seen := map[string]bool{}
		for _, l := range list {
			if l == "" || seen[l] {
				return fmt.Errorf("describe's %s %q must hold non-empty, unique names", name, list)
			}
			seen[l] = true
		}
	}
	return nil
}

func loginFileDeclarationError(info protocol.Info, m protocol.LoginMethod) error {
	f := m.File
	switch {
	case f.Import == "":
		return fmt.Errorf("login method %q takes a file but file.import is not set", m.Method)
	case f.Input == "":
		return fmt.Errorf("login method %q takes a file but file.input is not set", m.Method)
	case !slices.ContainsFunc(m.Inputs, func(in protocol.LoginInput) bool { return in.Name == f.Input }):
		return fmt.Errorf("login method %q has file.input %q, which is not one of its inputs", m.Method, f.Input)
	case !slices.Contains(info.Operations, protocol.OpLoginFile):
		return fmt.Errorf("login method %q takes a file but operations %v do not list %q", m.Method, info.Operations, protocol.OpLoginFile)
	}
	return nil
}

func checkLoginFile(ext *host.Extension, m protocol.LoginMethod, good map[string]string) []error {
	if err := loginFileDeclarationError(ext.Info(), m); err != nil {
		return []error{err}
	}
	var problems []error
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	_, e := ext.LoginFile(ctx, nil, protocol.Login{Method: m.Method, Input: map[string]string{m.File.Input: "not a file"}})
	switch {
	case e == nil:
		problems = append(problems, fmt.Errorf("login_file of %q for a file that is not a credential file got a result, want an error", m.Method))
	case slices.Contains([]string{llm.CodeExtensionCrashed, llm.CodeExtensionProtocol, llm.CodeExtensionTimeout, llm.CodeExtensionUnavailable, llm.CodeInternal}, e.Code):
		problems = append(problems, fmt.Errorf("login_file of %q for a file that is not a credential file got %s, want the extension to refuse it", m.Method, jsonString(e)))
	}
	select {
	case <-ext.Exited():
		problems = append(problems, fmt.Errorf("the program exited on a login_file call of %q for a file that is not a credential file", m.Method))
	default:
	}
	if good == nil {
		return problems
	}
	res, e := ext.LoginFile(ctx, nil, protocol.Login{Method: m.Method, Input: good})
	switch {
	case e != nil:
		problems = append(problems, fmt.Errorf("login_file of %q for a good file got %s, want a result", m.Method, jsonString(e)))
	case res == nil || res.ID == "":
		problems = append(problems, fmt.Errorf("login_file of %q for a good file got %s, want a result with an ID", m.Method, jsonString(res)))
	}
	return problems
}
