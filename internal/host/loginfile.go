package host

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const maxFileAccountID = 1024

var replyCode = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

func ReadsLoginFiles(info protocol.Info) bool {
	return info.ProtocolMinor >= protocol.DeclaresMinor && slices.Contains(info.Operations, protocol.OpLoginFile)
}

func declared(info protocol.Info) protocol.Info {
	if info.ProtocolMinor < protocol.CredentialShapeMinor {
		info.Credential = nil
	}
	if info.Credential != nil && info.ProtocolMinor < protocol.TokenPrefixesMinor && len(info.Credential.TokenPrefixes) > 0 {
		shape := *info.Credential
		shape.TokenPrefixes = nil
		info.Credential = &shape
	}
	if info.ProtocolMinor < protocol.EndpointFormatsMinor {
		info.EndpointFormats = nil
	}
	if info.ProtocolMinor < protocol.KeyEndpointFormatsMinor {
		info.KeyEndpointFormats = nil
	}
	if info.ProtocolMinor < protocol.HeadersWithReplyMinor {
		info.HeadersWithReply = false
	}
	info.LoginMethods = declaredAccess(info)
	if info.ProtocolMinor >= protocol.DeclaresMinor {
		return info
	}
	info.Catalogue, info.PayloadChannel, info.ModelLists, info.KeepsLiteOutput = nil, "", nil, false
	if slices.ContainsFunc(info.LoginMethods, func(m protocol.LoginMethod) bool { return m.File != nil }) {
		methods := slices.Clone(info.LoginMethods)
		for i := range methods {
			methods[i].File = nil
		}
		info.LoginMethods = methods
	}
	return info
}

func declaredAccess(info protocol.Info) []protocol.LoginMethod {
	keepsAccess := func(m protocol.LoginMethod) bool {
		return m.Access == "" || info.ProtocolMinor >= protocol.LoginAccessMinor && protocol.ValidAccess(m.Access)
	}
	keepsAbout := func(m protocol.LoginMethod) bool {
		return m.About == "" && !m.More || info.ProtocolMinor >= protocol.LoginAboutMinor && len(m.About) <= protocol.MaxLoginAbout
	}
	if slices.IndexFunc(info.LoginMethods, func(m protocol.LoginMethod) bool { return !keepsAccess(m) || !keepsAbout(m) }) < 0 {
		return info.LoginMethods
	}
	methods := slices.Clone(info.LoginMethods)
	for i := range methods {
		if !keepsAccess(methods[i]) {
			methods[i].Access = ""
		}
		if !keepsAbout(methods[i]) {
			if info.ProtocolMinor < protocol.LoginAboutMinor {
				methods[i].More = false
			}
			methods[i].About = ""
		}
	}
	return methods
}

func (e *Extension) LoginFile(ctx context.Context, existing *protocol.Account, login protocol.Login) (*protocol.FileAccount, *llm.Error) {
	var account *protocol.Account
	held := protocol.Account{}
	if existing != nil {
		held = protocol.Account{ID: existing.ID, Settings: existing.Settings}
		account = &protocol.Account{ID: existing.ID, Settings: existing.Settings}
		if existing.Credential != nil {
			account.Credential = &protocol.Credential{Kind: existing.Credential.Kind}
		}
	}
	secretInputs := map[string]bool{}
	for _, m := range e.info.LoginMethods {
		if m.Method == login.Method {
			for _, in := range m.Inputs {
				secretInputs[in.Name] = in.Secret
			}
		}
	}
	secrets := map[string]string{}
	found := e.accountPieces(held)
	for k, v := range login.Input {
		if !secretInputs[k] {
			continue
		}
		secrets[k] = v
		var obj map[string]json.RawMessage
		if json.Unmarshal([]byte(v), &obj) == nil && obj != nil {
			found = found.add(e.accountPieces(protocol.Account{Settings: json.RawMessage(v)}))
		}
	}
	release := e.out.hold()
	defer release(true)
	fileSecrets := []*protocol.Credential{inputCredential(secrets), secretsCredential(found.secrets)}
	for i, c := range fileSecrets {
		e.held.add(fmt.Sprintf("%s login file %d", held.ID, i), c)
	}
	rev := e.held.pkgRev.Load()
	redact := e.live(protocol.NewRedactor(append(append(fileSecrets, e.holdSettings(held)), e.held.packageSecrets()...)...), rev)
	scrub := func(s string) string { return found.remove(redact.String(s)) }
	ctx, cancel := e.limited(ctx, protocol.OpLoginFile, held.ID)
	defer cancel()
	conn, lerr := e.dial(ctx)
	if lerr != nil {
		return nil, lerr
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	call := protocol.Call{Type: protocol.TypeCall, ID: e.nextID(), Op: protocol.OpLoginFile, Account: account, Login: &login}
	if err := protocol.WriteFrame(conn, call); err != nil {
		return nil, callError(ctx, e, redact, err)
	}
	var r protocol.Reply
	if err := protocol.ReadFrame(conn, &r); err != nil {
		return nil, callError(ctx, e, redact, err)
	}
	switch {
	case r.Type == protocol.TypeLoginFileResult && r.File != nil:
		f := *r.File
		if msg := validFileAccount(f); msg != "" {
			return nil, &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("extension %s read a file into an account whose %s", e.manifest.ID, msg)}
		}
		if settings := string(f.Settings); scrub(settings) != settings {
			return nil, &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("extension %s read a file into an account whose settings hold a secret", e.manifest.ID)}
		}
		f.ID, f.Label = scrub(f.ID), scrub(f.Label)
		if f.Reply != nil {
			reply := make(map[string]string, len(f.Reply))
			for k, v := range f.Reply {
				reply[scrub(k)] = scrub(v)
			}
			f.Reply = reply
		}
		return &f, nil
	case r.Type == llm.EventError && r.Error != nil:
		return nil, e.normalizeEvent(found.event(redact.Event(r.Event))).Error
	}
	return nil, &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("extension %s replied %q to a login_file call", e.manifest.ID, redact.String(r.Type))}
}

func validFileAccount(f protocol.FileAccount) string {
	switch {
	case f.ID == "" || len(f.ID) > maxFileAccountID:
		return fmt.Sprintf("ID is empty or longer than %d bytes", maxFileAccountID)
	case len(f.Label) > protocol.MaxIdentityValue:
		return fmt.Sprintf("label is longer than %d bytes", protocol.MaxIdentityValue)
	case f.AuthCode != "" && !replyCode.MatchString(f.AuthCode):
		return "auth_code is not a lower-case letter followed by at most 63 lower-case letters, digits and underscores"
	case len(f.Reply) > protocol.MaxIdentityFields:
		return fmt.Sprintf("reply has more than %d fields", protocol.MaxIdentityFields)
	}
	for k, v := range f.Reply {
		if k == "" || len(k) > protocol.MaxIdentityKey || len(v) > protocol.MaxIdentityValue {
			return fmt.Sprintf("reply has a field whose name is empty or longer than %d bytes, or whose value is longer than %d", protocol.MaxIdentityKey, protocol.MaxIdentityValue)
		}
	}
	if msg := validGrantSettings(f.Settings); msg != "" {
		return "settings " + msg
	}
	return ""
}

func (g *Managed) LoginFile(ctx context.Context, existing *protocol.Account, login protocol.Login) (*protocol.FileAccount, *llm.Error) {
	if !ReadsLoginFiles(g.Info()) {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf("extension %s reads no credential files", g.Info().ID), Scope: llm.ScopeRequest}
	}
	defer g.beginCall(ctx)()
	ext, e := g.ensure(ctx)
	if e != nil {
		return nil, e
	}
	return ext.LoginFile(ctx, existing, login)
}
