package acl

import (
	"testing"

	"github.com/cicwak/mcp-telegram/internal/config"
)

func TestCheckerNumericTypedIDsAndDefaultDeny(t *testing.T) {
	checker, err := NewChecker(config.ACLConfig{Chats: []config.ChatRule{
		{Match: "user:100", Permissions: []config.Permission{config.PermRead}},
		{Match: "chat:100", Permissions: []config.Permission{config.PermRead}},
		{Match: "channel:100", Permissions: []config.Permission{config.PermRead}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, identity := range []PeerIdentity{{Kind: KindUser, ID: 100}, {Kind: KindChat, ID: 100}, {Kind: KindChannel, ID: 100}} {
		if !checker.Allowed(identity, config.PermRead) {
			t.Fatalf("expected %+v to be allowed", identity)
		}
	}
	if checker.MatchesAny(PeerIdentity{Kind: KindUser, ID: 101}) {
		t.Fatal("unknown numeric peer must be denied")
	}
}

func TestCheckerRejectsNonNumericMatchers(t *testing.T) {
	for _, match := range []string{"@alice", "+79001234567", "user:nope", "chat:-1", "channel:0"} {
		_, err := NewChecker(config.ACLConfig{Chats: []config.ChatRule{{Match: match, Permissions: []config.Permission{config.PermRead}}}})
		if err == nil {
			t.Fatalf("expected %q to be rejected", match)
		}
	}
}
