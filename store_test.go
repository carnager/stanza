package main

import (
	"path/filepath"
	"testing"
)

func TestStoreDedupAndEncryption(t *testing.T) {
	store, err := OpenMsgStore(filepath.Join(t.TempDir(), "messages.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if !store.Encrypted("alice@example.org") {
		t.Fatal("expected OMEMO enabled by default")
	}
	store.SetEncrypted("alice@example.org", false)
	if store.Encrypted("alice@example.org") {
		t.Fatal("expected OMEMO disabled after toggle")
	}

	if !store.AddMessage(Msg{
		ID: "orig-1", StanzaID: "mam-1", Chat: "alice@example.org",
		Sender: "alice@example.org", TS: 1000, Text: "hi",
	}, true) {
		t.Fatal("expected first insert to succeed")
	}
	// Duplicate with different ID but same MAM stanza-id must be deduplicated.
	if store.AddMessage(Msg{
		ID: "other-id", StanzaID: "mam-1", Chat: "alice@example.org",
		Sender: "alice@example.org", TS: 1000, Text: "hi",
	}, true) {
		t.Fatal("expected duplicate stanza_id to be ignored")
	}
	if !isValidJID("alice@example.org") || isValidJID("notajid") || isValidJID("alice@localhost") {
		t.Fatal("isValidJID failed")
	}
}
