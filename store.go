package main

import (
	"database/sql"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"time"
)

// MsgStore keeps chats, messages, contacts, and MAM cursors locally in messages.db.
// OMEMO cryptographic state lives in omemo.db.
type MsgStore struct {
	db *sql.DB
	mu sync.Mutex
}

type Chat struct {
	JID        string
	Name       string
	LastTS     int64
	LastText   string
	LastFromMe bool
	LastKind   string
	Unread     int
	Pinned     bool
	Archived   bool
	MutedUntil int64 // unix seconds; -1 = forever; 0 = not muted
	Encrypted  bool  // OMEMO enabled for outgoing messages (default true)
}

func (c Chat) Muted(now int64) bool { return c.MutedUntil < 0 || c.MutedUntil > now }

// AttachmentMeta stores protocol-neutral XMPP attachment metadata in messages.meta.
type AttachmentMeta struct {
	URL         string  `json:"url,omitempty"` // https://... or aesgcm://...
	Mime        string  `json:"mime,omitempty"`
	FileName    string  `json:"file_name,omitempty"`
	Size        uint64  `json:"size,omitempty"`
	Width       uint32  `json:"width,omitempty"`
	Height      uint32  `json:"height,omitempty"`
	DurationSec float32 `json:"duration_sec,omitempty"`
	Hash        string  `json:"hash,omitempty"`
	Encrypted   bool    `json:"encrypted,omitempty"` // aesgcm:// encrypted upload
	VoiceNote   bool    `json:"voice_note,omitempty"`
}

// LinkPreviewMeta stores a sender-attached or imported OpenGraph link preview.
type LinkPreviewMeta struct {
	URL       string `json:"url,omitempty"`
	Title     string `json:"title,omitempty"`
	Desc      string `json:"desc,omitempty"`
	ImagePath string `json:"image_path,omitempty"`
}

// QuoteMeta stores reply/quote metadata.
type QuoteMeta struct {
	TargetID  string `json:"target_id,omitempty"`
	AuthorJID string `json:"author_jid,omitempty"`
	Text      string `json:"text,omitempty"`
	ThumbPath string `json:"thumb_path,omitempty"`
	Video     bool   `json:"video,omitempty"`
}

// MsgMeta is JSON-serialized into messages.meta.
type MsgMeta struct {
	Attachment *AttachmentMeta  `json:"attachment,omitempty"`
	Preview    *LinkPreviewMeta `json:"preview,omitempty"`
	Quote      *QuoteMeta       `json:"quote,omitempty"`
	EditedAt   int64            `json:"edited_at,omitempty"`
	Encrypted  bool             `json:"encrypted,omitempty"`
}

type Msg struct {
	ID          string
	StanzaID    string // server-assigned XEP-0359 stanza-id / MAM archive ID
	Chat        string // bare JID
	SentTS      int64  // unix milliseconds for sub-second ordering
	Sender      string // bare JID
	SenderName  string
	FromMe      bool
	TS          int64 // unix seconds
	Text        string
	Kind        string // "", image, video, audio, voice, document
	Media       string // local file: thumbnail or full media
	Status      int    // own messages: 0 sent, 1 delivered, 2 read
	Meta        MsgMeta
	QuoteID     string
	QuoteSender string
	QuoteText   string
	Reactions   map[string]string // sender bare JID -> emoji
	Edited      bool
	Deleted     bool
	Forwarded   bool
}

type StoredContact struct {
	JID          string
	Name         string // roster name / custom nickname
	Nick         string // remote nick / vcard FN
	Subscription string // both, to, from, none
	AvatarHash   string
	AvatarPath   string
	UpdatedAt    int64
}

type MAMState struct {
	Chat   string // "" = account-wide archive
	LastID string
	LastTS int64
}

const (
	StatusSent = iota
	StatusDelivered
	StatusRead
)

func bareJID(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '/'); i >= 0 {
		s = s[:i]
	}
	return strings.ToLower(s)
}

func isValidJID(s string) bool {
	s = bareJID(s)
	local, domain, ok := strings.Cut(s, "@")
	if !ok || local == "" || domain == "" || strings.ContainsAny(s, " \t\r\n") {
		return false
	}
	return strings.Contains(domain, ".") && !strings.HasPrefix(domain, ".") && !strings.HasSuffix(domain, ".")
}

func isGroupChat(string) bool { return false }

func OpenMsgStore(path string) (*MsgStore, error) {
	db, err := sql.Open("sqlite3", "file:"+path+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
CREATE TABLE IF NOT EXISTS chats (
	jid          TEXT PRIMARY KEY,
	name         TEXT NOT NULL DEFAULT '',
	last_ts      INTEGER NOT NULL DEFAULT 0,
	unread       INTEGER NOT NULL DEFAULT 0,
	pinned       INTEGER NOT NULL DEFAULT 0,
	archived     INTEGER NOT NULL DEFAULT 0,
	muted_until  INTEGER NOT NULL DEFAULT 0,
	encrypted    INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS messages (
	chat         TEXT NOT NULL,
	id           TEXT NOT NULL,
	stanza_id    TEXT NOT NULL DEFAULT '',
	sent_ts      INTEGER NOT NULL DEFAULT 0,
	sender       TEXT NOT NULL DEFAULT '',
	sender_name  TEXT NOT NULL DEFAULT '',
	from_me      INTEGER NOT NULL DEFAULT 0,
	ts           INTEGER NOT NULL,
	text         TEXT NOT NULL DEFAULT '',
	kind         TEXT NOT NULL DEFAULT '',
	media        TEXT NOT NULL DEFAULT '',
	status       INTEGER NOT NULL DEFAULT 0,
	read         INTEGER NOT NULL DEFAULT 0,
	meta         TEXT NOT NULL DEFAULT '',
	quote_id     TEXT NOT NULL DEFAULT '',
	quote_sender TEXT NOT NULL DEFAULT '',
	quote_text   TEXT NOT NULL DEFAULT '',
	reactions    TEXT NOT NULL DEFAULT '',
	edited       INTEGER NOT NULL DEFAULT 0,
	deleted      INTEGER NOT NULL DEFAULT 0,
	forwarded    INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (chat, id)
);
CREATE INDEX IF NOT EXISTS messages_chat_ts ON messages(chat, ts);
CREATE INDEX IF NOT EXISTS messages_chat_sent_ts ON messages(chat, sent_ts);
CREATE INDEX IF NOT EXISTS messages_chat_stanza_id ON messages(chat, stanza_id) WHERE stanza_id != '';
CREATE TABLE IF NOT EXISTS contacts (
	jid          TEXT PRIMARY KEY,
	name         TEXT NOT NULL DEFAULT '',
	nick         TEXT NOT NULL DEFAULT '',
	subscription TEXT NOT NULL DEFAULT '',
	avatar_hash  TEXT NOT NULL DEFAULT '',
	avatar_path  TEXT NOT NULL DEFAULT '',
	updated_at   INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS mam_state (
	chat    TEXT PRIMARY KEY,
	last_id TEXT NOT NULL DEFAULT '',
	last_ts INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS link_previews (
	url     TEXT PRIMARY KEY,
	title   TEXT NOT NULL DEFAULT '',
	descr   TEXT NOT NULL DEFAULT '',
	site    TEXT NOT NULL DEFAULT '',
	image   TEXT NOT NULL DEFAULT '',
	video   INTEGER NOT NULL DEFAULT 0,
	fetched INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS chat_tombstones (
	jid  TEXT PRIMARY KEY,
	upto INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS drafts (
	jid  TEXT PRIMARY KEY,
	text TEXT NOT NULL DEFAULT '',
	data TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
`)
	if err != nil {
		return nil, err
	}
	return &MsgStore{db: db}, nil
}

func (s *MsgStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db.Close()
}

func (s *MsgStore) exec(q string, args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.db.Exec(q, args...)
}

func (s *MsgStore) Setting(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var v string
	s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	return v
}

func (s *MsgStore) SetSetting(key, value string) {
	s.exec(`INSERT INTO settings(key, value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
}

func (s *MsgStore) UpsertChat(jid, name string, ts int64, unread int) {
	jid = bareJID(jid)
	s.mu.Lock()
	defer s.mu.Unlock()
	if ts <= s.deletedUpto(jid) {
		return
	}
	s.db.Exec(`INSERT INTO chats(jid, name, last_ts, unread) VALUES(?,?,?,MAX(?,0))
		ON CONFLICT(jid) DO UPDATE SET
			name = CASE WHEN excluded.name != '' THEN excluded.name ELSE chats.name END,
			last_ts = MAX(chats.last_ts, excluded.last_ts),
			unread = CASE WHEN ? >= 0 THEN excluded.unread ELSE chats.unread END`,
		jid, name, ts, unread, unread)
}

func (s *MsgStore) SetChatName(jid, name string) {
	if name != "" {
		s.exec(`UPDATE chats SET name = ? WHERE jid = ?`, name, bareJID(jid))
	}
}

func (s *MsgStore) SetPinned(jid string, v bool) {
	s.exec(`UPDATE chats SET pinned = ? WHERE jid = ?`, v, bareJID(jid))
}

func (s *MsgStore) SetArchived(jid string, v bool) {
	s.exec(`UPDATE chats SET archived = ? WHERE jid = ?`, v, bareJID(jid))
}

func (s *MsgStore) SetMuted(jid string, until int64) {
	s.exec(`UPDATE chats SET muted_until = ? WHERE jid = ?`, until, bareJID(jid))
}

func (s *MsgStore) SetEncrypted(jid string, enc bool) {
	jid = bareJID(jid)
	s.exec(`INSERT INTO chats(jid, encrypted) VALUES(?,?)
		ON CONFLICT(jid) DO UPDATE SET encrypted = excluded.encrypted`, jid, enc)
}

func (s *MsgStore) Encrypted(jid string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	var enc bool
	if err := s.db.QueryRow(`SELECT encrypted FROM chats WHERE jid = ?`, bareJID(jid)).Scan(&enc); err != nil {
		return true // OMEMO on by default
	}
	return enc
}

func (s *MsgStore) SetUnread(jid string, n int) {
	s.exec(`UPDATE chats SET unread = ? WHERE jid = ?`, n, bareJID(jid))
}

func (s *MsgStore) deletedUpto(jid string) int64 {
	var upto int64
	s.db.QueryRow(`SELECT upto FROM chat_tombstones WHERE jid = ?`, jid).Scan(&upto)
	return upto
}

func (s *MsgStore) RemoveChat(jid string, upto int64, keepRow bool) (ids []string, media []string) {
	jid = bareJID(jid)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.db.Exec(`INSERT INTO chat_tombstones(jid, upto) VALUES(?,?)
		ON CONFLICT(jid) DO UPDATE SET upto = MAX(upto, excluded.upto)`, jid, upto)
	if rows, err := s.db.Query(`SELECT id, media FROM messages WHERE chat = ? AND ts <= ?`, jid, upto); err == nil {
		for rows.Next() {
			var id, m string
			if rows.Scan(&id, &m) == nil {
				ids = append(ids, id)
				if m != "" {
					media = append(media, m)
				}
			}
		}
		rows.Close()
	}
	s.db.Exec(`DELETE FROM messages WHERE chat = ? AND ts <= ?`, jid, upto)
	var left int
	s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE chat = ?`, jid).Scan(&left)
	switch {
	case left > 0:
		s.db.Exec(`UPDATE chats SET
			last_ts = (SELECT MAX(ts) FROM messages WHERE chat = ?1),
			unread = (SELECT COUNT(*) FROM messages WHERE chat = ?1 AND read = 0 AND from_me = 0)
			WHERE jid = ?1`, jid)
	case keepRow:
		s.db.Exec(`UPDATE chats SET unread = 0 WHERE jid = ?`, jid)
	default:
		s.db.Exec(`DELETE FROM chats WHERE jid = ?`, jid)
	}
	return ids, media
}

func (s *MsgStore) RemoveMessage(chat, id string) {
	chat = bareJID(chat)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.db.Exec(`DELETE FROM messages WHERE chat = ? AND id = ?`, chat, id)
	s.db.Exec(`UPDATE chats SET
		last_ts = COALESCE((SELECT MAX(ts) FROM messages WHERE chat = ?1), last_ts),
		unread = (SELECT COUNT(*) FROM messages WHERE chat = ?1 AND read = 0 AND from_me = 0)
		WHERE jid = ?1`, chat)
}

func (s *MsgStore) MediaInUse(path string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE media = ?`, path).Scan(&n)
	return n > 0
}

func marshalMeta(meta MsgMeta) string {
	if meta.Attachment == nil && meta.Preview == nil && meta.Quote == nil && meta.EditedAt == 0 && !meta.Encrypted {
		return ""
	}
	b, _ := json.Marshal(meta)
	return string(b)
}

// AddMessage stores a message. Returns true if it was new.
func (s *MsgStore) AddMessage(m Msg, countUnread bool) bool {
	m.Chat = bareJID(m.Chat)
	m.Sender = bareJID(m.Sender)
	if m.SentTS == 0 {
		m.SentTS = m.TS * 1000
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if m.TS <= s.deletedUpto(m.Chat) {
		return false
	}
	if m.StanzaID != "" {
		var existingID string
		if s.db.QueryRow(`SELECT id FROM messages WHERE chat = ? AND stanza_id = ? LIMIT 1`, m.Chat, m.StanzaID).Scan(&existingID) == nil {
			return false
		}
	}
	read := 1
	if countUnread && !m.FromMe {
		read = 0
	}
	metaJSON := marshalMeta(m.Meta)
	res, err := s.db.Exec(`INSERT OR IGNORE INTO messages(
		chat,id,stanza_id,sent_ts,sender,sender_name,from_me,ts,text,kind,media,status,read,meta,
		quote_id,quote_sender,quote_text,edited,deleted,forwarded)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.Chat, m.ID, m.StanzaID, m.SentTS, m.Sender, m.SenderName, m.FromMe, m.TS, m.Text, m.Kind, m.Media,
		m.Status, read, metaJSON, m.QuoteID, m.QuoteSender, m.QuoteText, m.Edited, m.Deleted, m.Forwarded)
	if err != nil {
		return false
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if m.StanzaID != "" {
			s.db.Exec(`UPDATE messages SET stanza_id = ? WHERE chat = ? AND id = ? AND stanza_id = ''`, m.StanzaID, m.Chat, m.ID)
		}
		return false
	}
	inc := 0
	if read == 0 {
		inc = 1
	}
	s.db.Exec(`INSERT INTO chats(jid, last_ts, unread) VALUES(?,?,?)
		ON CONFLICT(jid) DO UPDATE SET last_ts = MAX(chats.last_ts, excluded.last_ts), unread = chats.unread + excluded.unread`,
		m.Chat, m.TS, inc)
	if read == 0 {
		s.db.Exec(`UPDATE chats SET archived = 0 WHERE jid = ? AND muted_until = 0`, m.Chat)
	}
	return true
}

func (s *MsgStore) EditMessage(chat, id, text string, editedAt int64) bool {
	chat = bareJID(chat)
	s.mu.Lock()
	defer s.mu.Unlock()
	var realID, rawMeta string
	if s.db.QueryRow(`SELECT id, meta FROM messages WHERE chat = ? AND (id = ? OR stanza_id = ?) LIMIT 1`, chat, id, id).Scan(&realID, &rawMeta) != nil {
		return false
	}
	var meta MsgMeta
	if rawMeta != "" {
		json.Unmarshal([]byte(rawMeta), &meta)
	}
	meta.EditedAt = editedAt
	s.db.Exec(`UPDATE messages SET text = ?, meta = ?, edited = 1 WHERE chat = ? AND id = ?`,
		text, marshalMeta(meta), chat, realID)
	return true
}

func (s *MsgStore) UpdateMeta(chat, id string, fn func(*MsgMeta)) bool {
	chat = bareJID(chat)
	s.mu.Lock()
	defer s.mu.Unlock()
	var rawMeta string
	if s.db.QueryRow(`SELECT meta FROM messages WHERE chat = ? AND id = ?`, chat, id).Scan(&rawMeta) != nil {
		return false
	}
	var meta MsgMeta
	if rawMeta != "" {
		json.Unmarshal([]byte(rawMeta), &meta)
	}
	fn(&meta)
	s.db.Exec(`UPDATE messages SET meta = ? WHERE chat = ? AND id = ?`, marshalMeta(meta), chat, id)
	return true
}

func (s *MsgStore) DeleteMessage(chat, id string) bool {
	chat = bareJID(chat)
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`UPDATE messages SET text = '', media = '', kind = '', meta = '', deleted = 1, reactions = ''
		WHERE chat = ? AND (id = ? OR stanza_id = ?)`, chat, id, id)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

func (s *MsgStore) SetMedia(chat, id, path string) {
	s.exec(`UPDATE messages SET media = ? WHERE chat = ? AND id = ?`, path, bareJID(chat), id)
}

func (s *MsgStore) SetReaction(chat, id, sender, emoji string) bool {
	chat = bareJID(chat)
	sender = bareJID(sender)
	s.mu.Lock()
	defer s.mu.Unlock()
	var realID, raw string
	if s.db.QueryRow(`SELECT id, reactions FROM messages WHERE chat = ? AND (id = ? OR stanza_id = ?) LIMIT 1`, chat, id, id).Scan(&realID, &raw) != nil {
		return false
	}
	r := map[string]string{}
	json.Unmarshal([]byte(raw), &r)
	if emoji == "" {
		delete(r, sender)
	} else {
		r[sender] = emoji
	}
	out := ""
	if len(r) > 0 {
		b, _ := json.Marshal(r)
		out = string(b)
	}
	s.db.Exec(`UPDATE messages SET reactions = ? WHERE chat = ? AND id = ?`, out, chat, realID)
	return true
}

func (s *MsgStore) SetStatus(chat string, ids []string, status int) {
	if len(ids) == 0 {
		return
	}
	chat = bareJID(chat)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		s.db.Exec(`UPDATE messages SET status = MAX(status, ?) WHERE chat = ? AND from_me = 1 AND (id = ? OR stanza_id = ?)`,
			status, chat, id, id)
	}
}

// MarkStatusUpTo marks all own messages in chat up to and including targetID with at least status.
func (s *MsgStore) MarkStatusUpTo(chat, targetID string, status int) bool {
	chat = bareJID(chat)
	s.mu.Lock()
	defer s.mu.Unlock()
	var ts, sentTS int64
	if s.db.QueryRow(`SELECT ts, sent_ts FROM messages WHERE chat = ? AND (id = ? OR stanza_id = ?) LIMIT 1`, chat, targetID, targetID).Scan(&ts, &sentTS) != nil {
		return false
	}
	s.db.Exec(`UPDATE messages SET status = MAX(status, ?) WHERE chat = ? AND from_me = 1 AND (ts < ? OR (ts = ? AND sent_ts <= ?))`,
		status, chat, ts, ts, sentTS)
	return true
}

func (s *MsgStore) Chats() []Chat {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT c.jid, c.name, c.last_ts, c.unread, c.pinned, c.archived, c.muted_until, c.encrypted,
		COALESCE(m.text, ''), COALESCE(m.from_me, 0), COALESCE(m.kind, '')
		FROM chats c LEFT JOIN messages m ON m.rowid = (SELECT rowid FROM messages WHERE chat = c.jid AND deleted = 0 ORDER BY ts DESC, sent_ts DESC LIMIT 1)
		WHERE c.last_ts > 0 ORDER BY c.pinned DESC, c.last_ts DESC`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Chat
	for rows.Next() {
		var c Chat
		rows.Scan(&c.JID, &c.Name, &c.LastTS, &c.Unread, &c.Pinned, &c.Archived, &c.MutedUntil, &c.Encrypted,
			&c.LastText, &c.LastFromMe, &c.LastKind)
		out = append(out, c)
	}
	return out
}

func (s *MsgStore) Chat(jid string) (Chat, bool) {
	jid = bareJID(jid)
	s.mu.Lock()
	defer s.mu.Unlock()
	c := Chat{JID: jid, Encrypted: true}
	err := s.db.QueryRow(`SELECT name, last_ts, unread, pinned, archived, muted_until, encrypted FROM chats WHERE jid = ?`, jid).
		Scan(&c.Name, &c.LastTS, &c.Unread, &c.Pinned, &c.Archived, &c.MutedUntil, &c.Encrypted)
	return c, err == nil
}

func (s *MsgStore) ChatName(jid string) string {
	c, _ := s.Chat(jid)
	return c.Name
}

func (s *MsgStore) SenderName(jid string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n string
	s.db.QueryRow(`SELECT sender_name FROM messages WHERE sender = ? AND sender_name != '' ORDER BY ts DESC LIMIT 1`, bareJID(jid)).Scan(&n)
	return n
}

type ChatCounts struct {
	Messages, Media, Files int
	First                  int64
}

func (s *MsgStore) ChatCounts(chat string) ChatCounts {
	s.mu.Lock()
	defer s.mu.Unlock()
	var c ChatCounts
	s.db.QueryRow(`SELECT COUNT(*), COALESCE(MIN(ts), 0),
		COALESCE(SUM(kind IN ('image','video')), 0), COALESCE(SUM(kind = 'document'), 0)
		FROM messages WHERE chat = ? AND deleted = 0`, bareJID(chat)).Scan(&c.Messages, &c.First, &c.Media, &c.Files)
	return c
}

func (s *MsgStore) History(chat string, limit int, kinds ...string) []Msg {
	if len(kinds) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	args := []any{bareJID(chat)}
	for _, k := range kinds {
		args = append(args, k)
	}
	args = append(args, limit)
	rows, err := s.db.Query(`SELECT id, kind, media, text, ts, from_me, meta FROM messages
		WHERE chat = ? AND deleted = 0 AND kind IN (?`+strings.Repeat(",?", len(kinds)-1)+`)
		ORDER BY ts DESC, rowid DESC LIMIT ?`, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Msg
	for rows.Next() {
		m := Msg{Chat: bareJID(chat)}
		var rawMeta string
		if rows.Scan(&m.ID, &m.Kind, &m.Media, &m.Text, &m.TS, &m.FromMe, &rawMeta) == nil {
			if rawMeta != "" {
				json.Unmarshal([]byte(rawMeta), &m.Meta)
			}
			out = append(out, m)
		}
	}
	return out
}

func (s *MsgStore) LinkMessages(chat string) []Msg {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT id, text, ts, meta FROM messages
		WHERE chat = ? AND deleted = 0 AND text LIKE '%http%' ORDER BY ts DESC, rowid DESC`, bareJID(chat))
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Msg
	for rows.Next() {
		m := Msg{Chat: bareJID(chat)}
		var rawMeta string
		if rows.Scan(&m.ID, &m.Text, &m.TS, &rawMeta) == nil {
			if rawMeta != "" {
				json.Unmarshal([]byte(rawMeta), &m.Meta)
			}
			out = append(out, m)
		}
	}
	return out
}

const msgCols = `id, stanza_id, chat, sent_ts, sender, sender_name, from_me, ts, text, kind, media, status, meta, quote_id, quote_sender, quote_text, reactions, edited, deleted, forwarded`

func scanMsg(sc interface{ Scan(...any) error }) (Msg, error) {
	var m Msg
	var rawMeta, reactions string
	err := sc.Scan(&m.ID, &m.StanzaID, &m.Chat, &m.SentTS, &m.Sender, &m.SenderName, &m.FromMe, &m.TS, &m.Text,
		&m.Kind, &m.Media, &m.Status, &rawMeta, &m.QuoteID, &m.QuoteSender, &m.QuoteText,
		&reactions, &m.Edited, &m.Deleted, &m.Forwarded)
	if rawMeta != "" {
		json.Unmarshal([]byte(rawMeta), &m.Meta)
	}
	if reactions != "" {
		json.Unmarshal([]byte(reactions), &m.Reactions)
	}
	return m, err
}

func (s *MsgStore) Messages(chat string, limit int) []Msg {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT `+msgCols+` FROM
		(SELECT *, rowid AS rid FROM messages WHERE chat = ? ORDER BY ts DESC, sent_ts DESC, rowid DESC LIMIT ?) ORDER BY ts ASC, sent_ts ASC, rid ASC`, bareJID(chat), limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Msg
	for rows.Next() {
		if m, err := scanMsg(rows); err == nil {
			out = append(out, m)
		}
	}
	return out
}

func (s *MsgStore) Message(chat, id string) (Msg, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := scanMsg(s.db.QueryRow(`SELECT `+msgCols+` FROM messages WHERE chat = ? AND (id = ? OR stanza_id = ?) LIMIT 1`, bareJID(chat), id, id))
	return m, err == nil
}

func (s *MsgStore) LastMessage(chat string) (Msg, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := scanMsg(s.db.QueryRow(`SELECT `+msgCols+` FROM messages WHERE chat = ? ORDER BY ts DESC, sent_ts DESC LIMIT 1`, bareJID(chat)))
	return m, err == nil
}

func (s *MsgStore) TakeUnread(chat string) []Msg {
	chat = bareJID(chat)
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT id, stanza_id, sent_ts, sender, ts FROM messages WHERE chat = ? AND read = 0 AND from_me = 0 ORDER BY ts ASC, sent_ts ASC`, chat)
	var out []Msg
	if err == nil {
		for rows.Next() {
			m := Msg{Chat: chat}
			rows.Scan(&m.ID, &m.StanzaID, &m.SentTS, &m.Sender, &m.TS)
			out = append(out, m)
		}
		rows.Close()
	}
	s.db.Exec(`UPDATE messages SET read = 1 WHERE chat = ? AND read = 0`, chat)
	s.db.Exec(`UPDATE chats SET unread = 0 WHERE jid = ?`, chat)
	return out
}

// ---- Contacts & MAM state ----

func (s *MsgStore) UpsertContact(c StoredContact) {
	c.JID = bareJID(c.JID)
	if c.JID == "" {
		return
	}
	if c.UpdatedAt == 0 {
		c.UpdatedAt = time.Now().Unix()
	}
	s.exec(`INSERT INTO contacts(jid,name,nick,subscription,avatar_hash,avatar_path,updated_at)
		VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(jid) DO UPDATE SET
			name = CASE WHEN excluded.name != '' THEN excluded.name ELSE contacts.name END,
			nick = CASE WHEN excluded.nick != '' THEN excluded.nick ELSE contacts.nick END,
			subscription = CASE WHEN excluded.subscription != '' THEN excluded.subscription ELSE contacts.subscription END,
			avatar_hash = CASE WHEN excluded.avatar_hash != '' THEN excluded.avatar_hash ELSE contacts.avatar_hash END,
			avatar_path = CASE WHEN excluded.avatar_path != '' THEN excluded.avatar_path ELSE contacts.avatar_path END,
			updated_at = excluded.updated_at`,
		c.JID, c.Name, c.Nick, c.Subscription, c.AvatarHash, c.AvatarPath, c.UpdatedAt)
}

func (s *MsgStore) Contact(jid string) (StoredContact, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var c StoredContact
	err := s.db.QueryRow(`SELECT jid,name,nick,subscription,avatar_hash,avatar_path,updated_at FROM contacts WHERE jid = ?`, bareJID(jid)).
		Scan(&c.JID, &c.Name, &c.Nick, &c.Subscription, &c.AvatarHash, &c.AvatarPath, &c.UpdatedAt)
	return c, err == nil
}

func (s *MsgStore) AllContacts() []StoredContact {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT jid,name,nick,subscription,avatar_hash,avatar_path,updated_at FROM contacts`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []StoredContact
	for rows.Next() {
		var c StoredContact
		if rows.Scan(&c.JID, &c.Name, &c.Nick, &c.Subscription, &c.AvatarHash, &c.AvatarPath, &c.UpdatedAt) == nil {
			out = append(out, c)
		}
	}
	return out
}

func (s *MsgStore) GetMAMState(chat string) MAMState {
	chat = bareJID(chat)
	s.mu.Lock()
	defer s.mu.Unlock()
	st := MAMState{Chat: chat}
	s.db.QueryRow(`SELECT last_id, last_ts FROM mam_state WHERE chat = ?`, chat).Scan(&st.LastID, &st.LastTS)
	return st
}

func (s *MsgStore) SetMAMState(chat, lastID string, lastTS int64) {
	chat = bareJID(chat)
	s.exec(`INSERT INTO mam_state(chat, last_id, last_ts) VALUES(?,?,?)
		ON CONFLICT(chat) DO UPDATE SET
			last_id = CASE WHEN excluded.last_ts >= mam_state.last_ts AND excluded.last_id != '' THEN excluded.last_id ELSE mam_state.last_id END,
			last_ts = MAX(mam_state.last_ts, excluded.last_ts)`, chat, lastID, lastTS)
}

// ---- Link previews, drafts, find ----

func (s *MsgStore) LinkPreview(url string) (*LinkPreview, int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	lp := &LinkPreview{URL: url}
	var fetched int64
	err := s.db.QueryRow(`SELECT title, descr, site, image, video, fetched FROM link_previews WHERE url = ?`, url).
		Scan(&lp.Title, &lp.Desc, &lp.Site, &lp.Image, &lp.Video, &fetched)
	if err != nil {
		return nil, 0, false
	}
	if lp.Image != "" {
		if _, err := os.Stat(lp.Image); err != nil {
			lp.Image = ""
		}
	}
	return lp, fetched, true
}

func (s *MsgStore) SaveLinkPreview(lp *LinkPreview) {
	s.exec(`INSERT OR REPLACE INTO link_previews (url, title, descr, site, image, video, fetched) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		lp.URL, lp.Title, lp.Desc, lp.Site, lp.Image, lp.Video, time.Now().Unix())
}

func (s *MsgStore) SetDraft(jid, text, data string) {
	jid = bareJID(jid)
	if data == "" {
		s.exec(`DELETE FROM drafts WHERE jid = ?`, jid)
		return
	}
	s.exec(`INSERT INTO drafts(jid, text, data) VALUES(?,?,?)
		ON CONFLICT(jid) DO UPDATE SET text = excluded.text, data = excluded.data`, jid, text, data)
}

func (s *MsgStore) Drafts() (texts, data map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	texts, data = map[string]string{}, map[string]string{}
	rows, err := s.db.Query(`SELECT jid, text, data FROM drafts`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var j, t, d string
		if rows.Scan(&j, &t, &d) == nil {
			texts[j], data[j] = t, d
		}
	}
	return
}

type FindHit struct {
	ID    string `json:"id"`
	Depth int    `json:"depth"`
}

func (s *MsgStore) Find(chat, q string, limit int) []FindHit {
	q = strings.ToLower(q)
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT id, text, deleted FROM messages WHERE chat = ? ORDER BY ts DESC, sent_ts DESC, rowid DESC`, bareJID(chat))
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []FindHit
	depth := 0
	for rows.Next() {
		var id, text string
		var deleted bool
		if rows.Scan(&id, &text, &deleted) != nil {
			continue
		}
		depth++
		if !deleted && text != "" && strings.Contains(strings.ToLower(stripMarkup(text)), q) {
			out = append(out, FindHit{id, depth})
			if len(out) == limit {
				break
			}
		}
	}
	return out
}
