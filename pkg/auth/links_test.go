package auth

import (
	"bytes"
	"errors"
	"os"
	"testing"
	"time"
)

func TestAccountLinks(t *testing.T) {
	l := Local{Directory: t.TempDir()}
	const password = "long-test-password"
	if err := l.SetAdmin("root", password); err != nil {
		t.Fatal(err)
	}
	actor, revision, ok := l.Authenticate("root", password)
	if !ok {
		t.Fatal("admin sign-in")
	}
	issue := func(action string) IssuedLink {
		t.Helper()
		req := LinkRequest{Action: action, Username: "sam"}
		if action == "invite" {
			req.Role = Creator
		} else {
			account, ok := l.Account(req.Username)
			if !ok {
				t.Fatal("missing account")
			}
			req.EditTag = account.EditTag
		}
		link, err := l.ManageLink(actor, revision, req, nil)
		if err != nil {
			t.Fatal(err)
		}
		return link
	}
	invalid := func(link IssuedLink) {
		t.Helper()
		if err := l.RedeemLink(link.Token, password); !errors.Is(err, ErrInvalidLink) {
			t.Fatalf("unexpected redemption: %v", err)
		}
	}

	first := issue("invite")
	path, _ := l.path("sam")
	file, err := os.ReadFile(path)
	if err != nil || bytes.Contains(file, []byte(first.Token)) {
		t.Fatal("unsafe credential storage")
	}
	if remaining := time.Until(time.Unix(first.Expires, 0)); remaining < 23*time.Hour || remaining > 24*time.Hour {
		t.Fatal(remaining)
	}
	id, ok := l.Lookup("sam")
	if !ok || id.Role != Creator {
		t.Fatal("pending identity missing")
	}
	if _, _, ok := l.Authenticate("sam", password); ok {
		t.Fatal("pending account signed in")
	}
	replaced := issue("reissue")
	invalid(first)
	issue("revoke")
	invalid(replaced)
	expired := issue("reissue")
	c, _ := l.read("sam")
	c.LinkExpires = time.Now().Unix() - 1
	if err := l.writeCredential(path, c); err != nil {
		t.Fatal(err)
	}
	invalid(expired)

	link := issue("reissue")
	if err := l.RedeemLink(link.Token, "short"); !errors.Is(err, ErrPasswordPolicy) {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- l.RedeemLink(link.Token, password) }()
	}
	var successes int
	for range 2 {
		if err := <-results; err == nil {
			successes++
		} else if !errors.Is(err, ErrInvalidLink) {
			t.Fatal(err)
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent successes: %d", successes)
	}
	current, rev, ok := l.Authenticate("sam", password)
	if !ok || current != id {
		t.Fatal("activation lost original identity")
	}
	reset := issue("reset")
	if remaining := time.Until(time.Unix(reset.Expires, 0)); remaining < 29*time.Minute || remaining > 30*time.Minute {
		t.Fatal(remaining)
	}
	if !l.Current(current, rev) {
		t.Fatal("issuing link ended existing sessions")
	}
	if err := l.RedeemLink(reset.Token, "new-test-password"); err != nil {
		t.Fatal(err)
	}
	if l.Current(current, rev) {
		t.Fatal("reset retained sessions")
	}
	if after, _, ok := l.Authenticate("sam", "new-test-password"); !ok || after != id {
		t.Fatal("reset lost identity")
	}
	invalid(reset)
	roleLink := issue("reset")
	if err := l.ChangeRole("sam", Admin); err != nil {
		t.Fatal(err)
	}
	invalid(roleLink)
	if err := l.ChangeRole("sam", Player); err != nil {
		t.Fatal(err)
	}
	invalid(roleLink)
	cliLink := issue("reset")
	if err := l.SetAccount("sam", password, Player); err != nil {
		t.Fatal(err)
	}
	invalid(cliLink)
	removed := issue("reset")
	if err := l.RemoveAccount("sam"); err != nil {
		t.Fatal(err)
	}
	issue("invite")
	invalid(removed)
	if err := l.SetAdmin("backup", password); err != nil {
		t.Fatal(err)
	}
	if err := l.ChangeRole("root", Player); err != nil {
		t.Fatal(err)
	}
	if _, err := l.ManageLink(actor, revision, LinkRequest{Action: "reissue", Username: "sam"}, nil); !errors.Is(err, ErrAccountChanged) {
		t.Fatal("stale admin grant")
	}
}
