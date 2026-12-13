package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "github.com/mattn/go-sqlite3"
)

func TestImportGajimHistory(t *testing.T) {
	dir := t.TempDir()
	gajimDir := filepath.Join(dir, "gajim")
	downloadsDir := filepath.Join(gajimDir, "downloads")
	cacheDir := filepath.Join(dir, "cache")
	if err := os.MkdirAll(downloadsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(downloadsDir, "pic.jpg"), []byte("fakejpeg"), 0o600); err != nil {
		t.Fatal(err)
	}

	gdb, err := sql.Open("sqlite3", filepath.Join(gajimDir, "logs.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = gdb.Exec(`
CREATE TABLE account (pk INTEGER PRIMARY KEY, jid TEXT NOT NULL);
CREATE TABLE remote (pk INTEGER PRIMARY KEY, jid TEXT NOT NULL);
CREATE TABLE contact (pk INTEGER PRIMARY KEY, fk_account_pk INTEGER, fk_remote_pk INTEGER, custom_name TEXT, remote_name TEXT, fallback_name TEXT, avatar_sha TEXT);
CREATE TABLE message (
	pk INTEGER PRIMARY KEY, fk_account_pk INTEGER, fk_remote_pk INTEGER, type INTEGER, direction INTEGER,
	timestamp FLOAT, state INTEGER, id TEXT, stanza_id TEXT, text TEXT, fk_encryption_pk INTEGER, correction_id TEXT
);
CREATE TABLE reply (fk_message_pk INTEGER PRIMARY KEY, id TEXT, "to" TEXT);
CREATE TABLE oob (pk INTEGER PRIMARY KEY, fk_message_pk INTEGER, url TEXT, description TEXT);
CREATE TABLE filetransfer (pk INTEGER PRIMARY KEY, fk_message_pk INTEGER, media_type TEXT, name TEXT, size INTEGER, width INTEGER, height INTEGER, path TEXT);
CREATE TABLE opengraph (pk INTEGER PRIMARY KEY, fk_message_pk INTEGER, "about" TEXT, title TEXT, description TEXT, image_bytes BLOB);
CREATE TABLE receipt (pk INTEGER PRIMARY KEY, fk_account_pk INTEGER, fk_remote_pk INTEGER, id TEXT, timestamp FLOAT);
CREATE TABLE displayed_marker (pk INTEGER PRIMARY KEY, fk_account_pk INTEGER, fk_remote_pk INTEGER, fk_occupant_pk INTEGER, id TEXT, timestamp FLOAT);
CREATE TABLE reaction (pk INTEGER PRIMARY KEY, fk_account_pk INTEGER, fk_remote_pk INTEGER, fk_occupant_pk INTEGER, id TEXT, direction INTEGER, emojis TEXT, timestamp FLOAT);
CREATE TABLE retraction (pk INTEGER PRIMARY KEY, fk_account_pk INTEGER, fk_remote_pk INTEGER, fk_occupant_pk INTEGER, id TEXT, direction INTEGER, timestamp FLOAT, state INTEGER);
CREATE TABLE mam_archive_state (pk INTEGER PRIMARY KEY, fk_account_pk INTEGER, fk_remote_pk INTEGER, to_stanza_id TEXT, to_stanza_ts FLOAT);

INSERT INTO account VALUES (1, 'me@example.org');
INSERT INTO remote VALUES (1, 'alice@example.org');
INSERT INTO contact VALUES (1, 1, 1, 'Alice', '', '', 'abc123');
INSERT INTO message VALUES (1, 1, 1, 1, 1, 1700000100.5, 2, 'm1', 'sid1', 'hello world', 1, NULL);
INSERT INTO message VALUES (2, 1, 1, 1, 1, 1700000110.0, 2, 'm1-edit', 'sid1e', 'hello edited!', 1, 'm1');
INSERT INTO message VALUES (3, 1, 1, 1, 2, 1700000200.0, 2, 'm2', 'sid2', '> hello edited!' || char(10) || 'reply text', 1, NULL);
INSERT INTO reply VALUES (3, 'm1', 'alice@example.org');
INSERT INTO message VALUES (4, 1, 1, 1, 1, 1700000300.0, 2, 'm3', 'sid3', 'aesgcm://up.example.org/pic.jpg#001122', 1, NULL);
INSERT INTO oob VALUES (1, 4, 'aesgcm://up.example.org/pic.jpg#001122', '');
INSERT INTO filetransfer VALUES (1, 4, 'image/jpeg', 'pic.jpg', 8, 100, 100, 'pic.jpg');
INSERT INTO message VALUES (5, 1, 1, 1, 2, 1700000400.0, 2, 'm4', 'sid4', 'secret gone', 1, NULL);
INSERT INTO retraction VALUES (1, 1, 1, NULL, 'm4', 2, 1700000405.0, 1);
INSERT INTO reaction VALUES (1, 1, 1, NULL, 'm2', 1, '🔥;👍', 1700000250.0);
INSERT INTO displayed_marker VALUES (1, 1, 1, NULL, 'm2', 1700000250.0);
INSERT INTO mam_archive_state VALUES (1, 1, 1, 'sid4', 1700000400.0);
`)
	if err != nil {
		t.Fatal(err)
	}
	gdb.Close()

	store, err := OpenMsgStore(filepath.Join(dir, "messages.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	res, err := ImportGajimHistory(gajimDir, store, cacheDir)
	if err != nil {
		t.Fatalf("ImportGajimHistory: %v", err)
	}
	if res.AccountJID != "me@example.org" || res.Chats != 1 || res.MessagesAdded != 4 || res.Edits != 1 || res.Reactions != 1 || res.Retractions != 1 || res.MediaCopied != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}

	// Verify idempotency on second run.
	res2, err := ImportGajimHistory(gajimDir, store, cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	if res2.MessagesAdded != 0 {
		t.Fatalf("expected 0 new messages on re-import, got %d", res2.MessagesAdded)
	}

	m1, ok := store.Message("alice@example.org", "m1")
	if !ok || !m1.Edited || m1.Text != "hello edited!" {
		t.Fatalf("m1 edit mismatch: %+v", m1)
	}
	m2, ok := store.Message("alice@example.org", "m2")
	if !ok || m2.QuoteID != "m1" || m2.Text != "reply text" || m2.Status != StatusRead || m2.Reactions["alice@example.org"] != "🔥" {
		t.Fatalf("m2 mismatch: %+v", m2)
	}
	m3, ok := store.Message("alice@example.org", "m3")
	if !ok || m3.Kind != "image" || m3.Media == "" {
		t.Fatalf("m3 media mismatch: %+v", m3)
	}
	m4, ok := store.Message("alice@example.org", "m4")
	if !ok || !m4.Deleted {
		t.Fatalf("m4 retraction mismatch: %+v", m4)
	}
	if mam := store.GetMAMState(""); mam.LastID != "sid4" {
		t.Fatalf("expected MAM watermark sid4, got %+v", mam)
	}
}
