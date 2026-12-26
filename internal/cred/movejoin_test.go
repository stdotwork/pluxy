package cred

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

var jane = map[string]string{"email": "jane@example.test"}

func signInOf(id, refresh string, issued time.Time) Record {
	r := ownSignIn(id, refresh)
	r.Identity, r.IssuedAt = jane, issued
	return r
}

func homeWithJane(t *testing.T) *Manager {
	t.Helper()
	m, _ := emptyManager(t, &fakeProvider{}, Options{})
	if _, err := m.Create(signInOf("work", "refresh-home", time.Time{})); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestAMoveOfAnAccountTheHomeHasKeepsTheSignInThatWorks(t *testing.T) {
	t.Parallel()
	used := func(p *fakeProvider) { p.used = map[string]bool{"refresh-device": true} }
	for name, c := range map[string]struct {
		home, device func(*Record)
		issued       time.Duration
		provider     func(*fakeProvider)
		want         string
		renewed      int
	}{
		"the device signed in after the home":                        {issued: time.Hour, want: "refresh-1", renewed: 1},
		"the device signed in after the home, but that one ended":    {issued: time.Hour, provider: used, want: "refresh-home", renewed: 1},
		"the home's was renewed since":                               {issued: -time.Hour, want: "refresh-home"},
		"the device's is a copy from a file":                         {issued: time.Hour, device: fromFile(2 * time.Hour), want: "refresh-home"},
		"the home's is a copy from a file":                           {issued: -time.Hour, home: fromFile(2 * time.Hour), want: "refresh-1", renewed: 1},
		"both are copies from a file, and the device's lasts longer": {home: fromFile(time.Hour), device: fromFile(2 * time.Hour), want: "refresh-1", renewed: 1},
		"both are copies from a file, and the home's lasts longer":   {issued: time.Hour, home: fromFile(2 * time.Hour), device: fromFile(time.Hour), want: "refresh-home"},
		"the device's cannot renew":                                  {issued: time.Hour, device: func(r *Record) { r.Credential.RefreshToken = "" }, want: "refresh-home"},
		"the home's cannot renew":                                    {issued: -time.Hour, home: func(r *Record) { r.Credential.RefreshToken = "" }, want: "refresh-1", renewed: 1},
		"both are the same one":                                      {issued: time.Hour, device: func(r *Record) { r.Credential.RefreshToken = "refresh-home" }, want: "refresh-home"},
		"the home's needs a new sign-in, whatever their age":         {issued: -time.Hour, home: func(r *Record) { r.State = StateReauth }, want: "refresh-device"},
		"the home's is on hold":                                      {issued: -time.Hour, home: func(r *Record) { r.State = StateHeld }, want: "refresh-device"},
	} {
		t.Run(name, func(t *testing.T) {
			p := &fakeProvider{}
			if c.provider != nil {
				c.provider(p)
			}
			m, _ := emptyManager(t, p, Options{})
			now := time.Now()
			held, moved := signInOf("work", "refresh-home", now.Add(-2*time.Hour)), signInOf("mine", "refresh-device", now.Add(-2*time.Hour+c.issued))
			for r, f := range map[*Record]func(*Record){&held: c.home, &moved: c.device} {
				if f != nil {
					f(r)
				}
			}
			if _, err := m.Create(held); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if id, err := m.AcceptMove("device-1", "move-a", moved); err != nil || id != "work" {
					t.Fatalf("AcceptMove = %q, %v; want the home's own work", id, err)
				}
			}
			rec, _ := m.Record("work")
			if len(m.Records()) != 1 || rec.Credential.RefreshToken != c.want || !m.Refreshable(rec) || !rec.Usable() {
				t.Fatalf("%d accounts, work holds %q, usable %v; want one, usable with %q", len(m.Records()), rec.Credential.RefreshToken, rec.Usable(), c.want)
			}
			if p.calls != c.renewed {
				t.Errorf("%d renewals at the provider, want %d", p.calls, c.renewed)
			}
		})
	}
}

func fromFile(lasts time.Duration) func(*Record) {
	return func(r *Record) { r.FromFile, r.Credential.ExpiresAt = true, time.Now().Add(lasts).Unix() }
}

func TestAMoveWhoseNewerSignInCannotBeCheckedNowEndsLater(t *testing.T) {
	p := &fakeProvider{fail: &llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeEndpoint, Message: "the provider is busy"}}
	m, _ := emptyManager(t, p, Options{})
	if _, err := m.Create(signInOf("work", "refresh-home", time.Now().Add(-time.Hour))); err != nil {
		t.Fatal(err)
	}
	moved := signInOf("mine", "refresh-device", time.Now())
	if _, err := m.AcceptMove("device-1", "move-a", moved); !errors.Is(err, ErrMoveLater) || errors.Is(err, ErrConflict) {
		t.Fatalf("AcceptMove while the provider is busy = %v, want that the move ends later", err)
	}
	if rec, _ := m.Record("work"); rec.Credential.RefreshToken != "refresh-home" || rec.MovedFrom != nil || !rec.Usable() {
		t.Fatalf("the unfinished move changed the home's account: %+v", rec)
	}
	p.fail = nil
	if id, err := m.AcceptMove("device-1", "move-a", moved); err != nil || id != "work" {
		t.Fatalf("the move sent again = %q, %v; want work", id, err)
	}
	if rec, _ := m.Record("work"); rec.Credential.RefreshToken != "refresh-2" {
		t.Fatalf("work holds %q, want the device's, renewed", rec.Credential.RefreshToken)
	}
}

func TestAMovedSignInKeepsTheTimeItWasIssued(t *testing.T) {
	m, _ := emptyManager(t, &fakeProvider{}, Options{})
	monday := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	if _, err := m.AcceptMove("laptop", "move-a", signInOf("mine", "refresh-monday", monday)); err != nil {
		t.Fatal(err)
	}
	if rec, _ := m.Record("mine"); !rec.IssuedAt.Equal(monday) {
		t.Fatalf("the home dates the sign-in %v, want %v, when the provider issued it", rec.IssuedAt, monday)
	}
	if _, err := m.AcceptMove("desktop", "move-b", signInOf("mine", "refresh-tuesday", monday.Add(24*time.Hour))); err != nil {
		t.Fatal(err)
	}
	if rec, _ := m.Record("mine"); rec.Credential.RefreshToken != "refresh-1" {
		t.Fatalf("the home holds %q, want Tuesday's sign-in, renewed", rec.Credential.RefreshToken)
	}
}

func TestAMoveOfAnotherAccountWithTheSameEmailAddsIt(t *testing.T) {
	team := map[string]string{"email": "jane@example.test", "account_id": "team"}
	for name, c := range map[string]struct{ home, device map[string]string }{
		"the device's names its team": {jane, team},
		"the home's names its team":   {team, jane},
	} {
		t.Run(name, func(t *testing.T) {
			m, _ := emptyManager(t, &fakeProvider{}, Options{})
			held, moved := signInOf("work", "refresh-home", time.Now().Add(-time.Hour)), signInOf("mine", "refresh-device", time.Now())
			held.Identity, moved.Identity = c.home, c.device
			if _, err := m.Create(held); err != nil {
				t.Fatal(err)
			}
			if id, err := m.AcceptMove("device-1", "move-a", moved); err != nil || id != "mine" {
				t.Fatalf("AcceptMove = %q, %v; want it kept as mine beside work", id, err)
			}
			if rec, _ := m.Record("work"); rec.Credential.RefreshToken != "refresh-home" {
				t.Fatalf("work now holds %q", rec.Credential.RefreshToken)
			}
		})
	}
}

func homesCopyAfter(t *testing.T, moves ...string) Record {
	t.Helper()
	home, _ := emptyManager(t, &fakeProvider{}, Options{})
	if _, err := home.Create(signInOf("work", "refresh-home", time.Now())); err != nil {
		t.Fatal(err)
	}
	for _, move := range moves {
		if id, err := home.AcceptMove("device-of-"+move, move, signInOf("mine", "refresh-"+move, time.Now().Add(-time.Hour))); err != nil || id != "work" {
			t.Fatalf("the home took %s as %q, %v; want work", move, id, err)
		}
	}
	rec, _ := home.Record("work")
	return rec
}

func TestATakeOverEndsAPendingMoveOnlyWhenTheBackupShowsItWasTaken(t *testing.T) {
	t.Parallel()
	joined := homesCopyAfter(t, "move-a")
	off := joined
	off.Disabled = true
	sameToken := signInOf("work", "refresh-device", time.Now().Add(-240*time.Hour))
	sameTokenOff := sameToken
	sameTokenOff.Disabled = true
	needsLogin := func(r Record) Record { r.State, r.Reason = StateReauth, "invalid_grant"; return r }
	onHold := func(r Record) Record { r.State, r.Reason = StateHeld, "closed"; return r }
	as := func(id string, r Record) Record { r.ID = id; return r }
	onlyMine := map[string]string{"mine": "refresh-device"}
	onlyWork := map[string]string{"work": "refresh-device"}
	sameID := signInOf("mine", "refresh-home", time.Now().Add(-240*time.Hour))
	home := map[string]string{"work": "refresh-home"}
	both := map[string]string{"work": "refresh-home", "mine": "refresh-device"}
	for name, c := range map[string]struct {
		backup    Record
		want      map[string]string
		noneWorks bool
	}{
		"the backup names the move":                                {backup: joined, want: home},
		"the backup names the move, and the home's was turned off": {backup: off, want: home, noneWorks: true},
		"other devices' moves joined it since":                     {backup: homesCopyAfter(t, "move-a", "move-b", "move-c"), want: home},
		"the backup names only another device's move":              {backup: homesCopyAfter(t, "move-b"), want: both},
		"the backup is older than every move":                      {backup: homesCopyAfter(t), want: both},
		"the backup holds the very same sign-in":                   {backup: sameToken, want: map[string]string{"work": "refresh-device"}},
		"the backup holds the same sign-in, turned off":            {backup: sameTokenOff, want: onlyWork},
		"it took the move, but needs a new sign-in":                {backup: needsLogin(joined), want: both},
		"it took the move and later ones, but is on hold":          {backup: onHold(homesCopyAfter(t, "move-a", "move-b")), want: both},
		"same ID: it took the move":                                {backup: as("mine", joined), want: map[string]string{"mine": "refresh-home"}},
		"same ID: it took the move, but needs a new sign-in":       {backup: as("mine", needsLogin(joined)), want: onlyMine},
		"same ID: it took the move, but is on hold":                {backup: as("mine", onHold(joined)), want: onlyMine},
		"the very same sign-in needs a new one":                    {backup: needsLogin(sameToken), want: onlyWork, noneWorks: true},
		"same ID: the very same sign-in, turned off":               {backup: as("mine", sameTokenOff), want: onlyMine},
		"an older backup holds the user under the same ID":         {backup: sameID, want: map[string]string{"mine": "refresh-device"}},
	} {
		t.Run(name, func(t *testing.T) {
			m, _ := emptyManager(t, &fakeProvider{}, Options{})
			if _, err := m.Create(signInOf("mine", "refresh-device", time.Now())); err != nil {
				t.Fatal(err)
			}
			if _, err := m.StartMove("mine", "home-1", "move-a"); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				p, err := m.PlanTakeOver([]Record{c.backup}, false)
				if err != nil {
					t.Fatal(err)
				}
				if ids, err := m.TakeOver(p); err != nil || len(ids) != 1 || ids[0] != c.backup.ID {
					t.Fatalf("TakeOver = %v, %v; want %s", ids, err, c.backup.ID)
				}
				if _, err := m.AbortMoves("", "this pluxy is a home now"); err != nil {
					t.Fatal(err)
				}
			}
			got, tokens, usable := map[string]string{}, map[string]bool{}, false
			for _, r := range m.Records() {
				got[r.ID] = r.Credential.RefreshToken
				usable = usable || r.Usable()
				if tokens[r.Credential.RefreshToken] {
					t.Errorf("two accounts renew %s", r.Credential.RefreshToken)
				}
				tokens[r.Credential.RefreshToken] = true
				if r.Usable() && !m.Refreshable(r) {
					t.Errorf("%s is not renewed here after the take-over: %+v", r.ID, r)
				}
			}
			if !maps.Equal(got, c.want) {
				t.Fatalf("after the take-over this pluxy has %v, want %v", got, c.want)
			}
			if usable == c.noneWorks {
				t.Errorf("an account works here after the take-over: %v, want %v", usable, !c.noneWorks)
			}
		})
	}
}

func TestATakeOverFromABackupWithASpentTokenKeepsTheSignInThatWorks(t *testing.T) {
	for _, id := range []string{"work", "mine"} {
		t.Run("the backup has it as "+id, func(t *testing.T) {
			m, _ := emptyManager(t, &fakeProvider{used: map[string]bool{"refresh-spent": true}}, Options{})
			if _, err := m.Create(signInOf("mine", "refresh-device", time.Now().Add(-time.Hour))); err != nil {
				t.Fatal(err)
			}
			if _, err := m.StartMove("mine", "home-1", "move-a"); err != nil {
				t.Fatal(err)
			}
			p, err := m.PlanTakeOver([]Record{signInOf(id, "refresh-spent", time.Now().Add(-240*time.Hour))}, false)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := m.TakeOver(p); err != nil {
				t.Fatal(err)
			}
			if _, err := m.AbortMoves("", "this pluxy is a home now"); err != nil {
				t.Fatal(err)
			}
			for _, r := range m.Records() {
				_, err := m.Refresh(context.Background(), r.ID)
				if r.ID == "mine" && err != nil {
					t.Errorf("renewing the device's own sign-in: %v", err)
				}
			}
			if rec, ok := m.Record("mine"); !ok || !rec.Usable() {
				t.Fatalf("the device's working sign-in: %+v, kept %v; want it usable", rec, ok)
			}
		})
	}
}

func TestATakeOverMatchesAPausedMoveOfAnAccountThatNamesNoUser(t *testing.T) {
	m, _ := emptyManager(t, &fakeProvider{}, Options{})
	if _, err := m.Create(ownSignIn("mine", "refresh-device")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartMove("mine", "home-1", "move-a"); err != nil {
		t.Fatal(err)
	}
	backup := backupOf(ownSignIn("mine", "refresh-home"), "move-a")
	backup.State = StateReauth
	p, err := m.PlanTakeOver([]Record{backup}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.TakeOver(p); err != nil {
		t.Fatal(err)
	}
	if rec, _ := m.Record("mine"); !rec.Usable() || rec.Credential.RefreshToken != "refresh-device" {
		t.Fatalf("mine after the take-over: %+v; want the device's sign-in", rec)
	}
}

func TestTheMovesAnAccountTookOutliveARestart(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "credentials")
	m := managerIn(t, FileBackend{Dir: dir})
	if _, err := m.Create(signInOf("work", "refresh-home", time.Now())); err != nil {
		t.Fatal(err)
	}
	const more = 3
	for i := range maxEarlierMoves + 1 + more {
		if _, err := m.AcceptMove("device-1", fmt.Sprint("move-", i), signInOf("mine", "refresh-device", time.Now().Add(-time.Hour))); err != nil {
			t.Fatal(err)
		}
	}
	m.Close()
	rec, _ := managerIn(t, FileBackend{Dir: dir}).Record("work")
	if len(rec.EarlierMoves) != maxEarlierMoves || rec.tookMove(fmt.Sprint("move-", more-1)) || !rec.tookMove(fmt.Sprint("move-", more)) || !rec.tookMove(fmt.Sprint("move-", maxEarlierMoves+more)) {
		t.Fatalf("the account names %d earlier moves, from %v; want the newest %d and its last", len(rec.EarlierMoves), rec.EarlierMoves[:1], maxEarlierMoves)
	}
}

type fileLoginProvider struct{ *immediateLoginProvider }

func (p fileLoginProvider) Info() protocol.Info {
	info := p.immediateLoginProvider.Info()
	info.LoginMethods = append(info.LoginMethods, protocol.LoginMethod{Method: "file", Kind: protocol.LoginAPIKey,
		Inputs: []protocol.LoginInput{{Name: "json"}}, File: &protocol.LoginFile{Import: "thing", Input: "json"}})
	return info
}

func TestASignInTakenFromAFileSaysSoUntilItIsRenewed(t *testing.T) {
	store, err := openStore(t, FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	p := &immediateLoginProvider{fakeProvider: &fakeProvider{}, grant: grantLabelled("jane@example.test", jane)}
	m := NewManager(store, single{fileLoginProvider{p}}, Options{})
	t.Cleanup(m.Close)
	file := LoginRequest{Account: route.Account{ID: "work"}, Method: "file", Input: map[string]string{"json": "{}"}}
	check := func(when string, want bool) {
		t.Helper()
		if rec, _ := m.Record("work"); rec.FromFile != want {
			t.Fatalf("%s: from a file %v, want %v", when, rec.FromFile, want)
		}
	}
	if v, err := m.StartLogin(context.Background(), file); err != nil || v.State != LoginDone {
		t.Fatalf("the file login ended %+v, %v", v, err)
	}
	check("after the import", true)
	if _, err := m.Refresh(context.Background(), "work"); err != nil {
		t.Fatal(err)
	}
	check("after a renewal", false)
	file.Reauth = true
	if v, err := m.StartLogin(context.Background(), file); err != nil || v.State != LoginDone {
		t.Fatalf("the second file login ended %+v, %v", v, err)
	}
	check("after the file was imported again", true)
	p.grant = grantLabelled("jane@example.test", jane)
	p.grant.Credential.AccessToken = "access-new"
	if v := runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "work"}, Reauth: true}); v.State != LoginDone {
		t.Fatalf("the sign-in ended %+v", v)
	}
	check("after a sign-in", false)
}

func TestAMoveJoinedToAnAccountIsNotTakenAgainAfterThatAccountIsRemoved(t *testing.T) {
	m := homeWithJane(t)
	first, second := signInOf("mine", "refresh-1", time.Now().Add(-time.Hour)), signInOf("mine", "refresh-2", time.Now().Add(-time.Hour))
	if _, err := m.AcceptMove("device-1", "move-a", first); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AcceptMove("device-2", "move-b", second); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove("work"); err != nil {
		t.Fatal(err)
	}
	for device, move := range map[string]string{"device-1": "move-a", "device-2": "move-b"} {
		if id, err := m.AcceptMove(device, move, first); err != nil || id != "work" {
			t.Fatalf("%s's move sent again = %q, %v; want the answer it had", device, id, err)
		}
	}
	if n := len(m.Records()); n != 0 {
		t.Fatalf("a move sent again brought back %d accounts, want none", n)
	}
}

func TestAMoveOfAnAccountTheHomeHasIsRefusedWhenItCannotEndAsThatOne(t *testing.T) {
	t.Run("the device's pluxy knows only its own ID", func(t *testing.T) {
		m := homeWithJane(t)
		if _, err := m.AcceptMove("device-1", "move-a", signInOf("mine", "refresh-device", time.Time{})); !errors.Is(err, ErrConflict) {
			t.Fatalf("AcceptMove = %v, want a conflict", err)
		}
	})
	t.Run("the home's is turned off", func(t *testing.T) {
		m := homeWithJane(t)
		if _, err := m.SetDisabled("work", true); err != nil {
			t.Fatal(err)
		}
		if _, err := m.AcceptMove("device-1", "move-a", signInOf("mine", "refresh-device", time.Now())); !errors.Is(err, ErrConflict) {
			t.Fatalf("AcceptMove = %v, want a conflict", err)
		}
		if rec, _ := m.Record("work"); rec.Credential.RefreshToken != "refresh-home" || !rec.Disabled {
			t.Fatalf("the refused move changed the home's account: %+v", rec)
		}
	})
}

func TestAnAccountHandedOverUnderAnotherIDGoesOnceTheHomesArrives(t *testing.T) {
	m, _ := emptyManager(t, &fakeProvider{}, Options{})
	if err := m.SetLeaseHome("home-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(ownSignIn("mine", "refresh-1")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartMove("mine", "home-1", "move-a"); err != nil {
		t.Fatal(err)
	}
	lease := lent("mine").Credential
	if _, err := m.HandOver("mine", "move-a", "work", &lease); err != nil {
		t.Fatal(err)
	}
	if errs := m.SetLeased("home-1", nil, nil); len(errs) != 0 {
		t.Fatal(errs)
	}
	if _, ok := m.Record("mine"); !ok {
		t.Fatal("the account went before the home lent its own")
	}
	if errs := m.SetLeased("home-1", []Record{lent("work")}, nil); len(errs) != 0 {
		t.Fatal(errs)
	}
	if recs := m.Records(); len(recs) != 1 || recs[0].ID != "work" {
		t.Fatalf("the device has %+v, want only the home's work", recs)
	}
}

func TestSigningInToAnAccountTheHomeLendsAddsNoSecondOne(t *testing.T) {
	p := &immediateLoginProvider{fakeProvider: &fakeProvider{}, grant: grantLabelled("jane@example.test", jane)}
	m := loginManager(t, p)
	now := time.Now()
	m.now = func() time.Time { return now }
	if err := m.SetLeaseHome("home-1"); err != nil {
		t.Fatal(err)
	}
	lease := lent("work")
	lease.Identity, lease.Credential.ExpiresAt = jane, now.Add(time.Hour).Unix()
	if errs := m.SetLeased("home-1", []Record{lease}, nil); len(errs) != 0 {
		t.Fatal(errs)
	}

	v := runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "mine"}})
	if v.Error == nil || v.Error.Code != CodeSameAccount || v.SameAs != "" {
		t.Fatalf("a sign-in to an account the home lends ended %+v; want same_account and nothing to update here", v)
	}
	if n := len(m.Records()); n != 1 {
		t.Fatalf("there are %d accounts, want only the home's", n)
	}

	now = now.Add(2 * time.Hour)
	if v := runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "mine"}}); v.State != LoginDone {
		t.Fatalf("a sign-in while the home's token has run out ended %+v, want done, so this device can work", v)
	}
}
