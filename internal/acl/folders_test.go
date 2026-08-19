package acl

import (
	"context"
	"strings"
	"testing"

	"github.com/gotd/td/tg"
)

type fakeFolderAPI struct{ result *tg.MessagesDialogFilters }

func (f fakeFolderAPI) MessagesGetDialogFilters(context.Context) (*tg.MessagesDialogFilters, error) {
	return f.result, nil
}

func TestRulesFromFoldersExplicitNumericPeers(t *testing.T) {
	api := fakeFolderAPI{result: &tg.MessagesDialogFilters{Filters: []tg.DialogFilterClass{&tg.DialogFilter{
		ID:           2,
		PinnedPeers:  []tg.InputPeerClass{&tg.InputPeerChannel{ChannelID: 20}},
		IncludePeers: []tg.InputPeerClass{&tg.InputPeerUser{UserID: 10}, &tg.InputPeerChat{ChatID: 30}},
		ExcludePeers: []tg.InputPeerClass{&tg.InputPeerChat{ChatID: 30}},
	}}}}
	rules, err := RulesFromFolders(context.Background(), api, []int{2})
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 2 || rules[0].Match != "channel:20" || rules[1].Match != "user:10" {
		t.Fatalf("unexpected rules: %+v", rules)
	}
}

func TestRulesFromFoldersRejectsDynamicAndMissing(t *testing.T) {
	dynamic := fakeFolderAPI{result: &tg.MessagesDialogFilters{Filters: []tg.DialogFilterClass{&tg.DialogFilter{ID: 2, Groups: true}}}}
	if _, err := RulesFromFolders(context.Background(), dynamic, []int{2}); err == nil || !strings.Contains(err.Error(), "dynamic") {
		t.Fatalf("expected dynamic rejection, got %v", err)
	}
	if _, err := RulesFromFolders(context.Background(), dynamic, []int{9}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected missing rejection, got %v", err)
	}
}

func TestRulesFromFoldersUnionsSelectedFoldersAfterLocalExclusions(t *testing.T) {
	api := fakeFolderAPI{result: &tg.MessagesDialogFilters{Filters: []tg.DialogFilterClass{
		&tg.DialogFilter{ID: 2, IncludePeers: []tg.InputPeerClass{&tg.InputPeerUser{UserID: 10}}, ExcludePeers: []tg.InputPeerClass{&tg.InputPeerUser{UserID: 10}}},
		&tg.DialogFilter{ID: 3, IncludePeers: []tg.InputPeerClass{&tg.InputPeerUser{UserID: 10}}},
	}}}
	rules, err := RulesFromFolders(context.Background(), api, []int{2, 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 1 || rules[0].Match != "user:10" {
		t.Fatalf("unexpected union: %+v", rules)
	}
}
