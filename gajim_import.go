package main

import (
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type GajimImportResult struct {
	AccountJID    string
	Chats         int
	MessagesTotal int
	MessagesAdded int
	Edits         int
	Reactions     int
	Retractions   int
	MediaCopied   int
}

type GajimOMEMOImportResult struct {
	AccountJID    string
	DeviceID      uint32
	Identities    int
	PreKeys       int
	SignedPreKeys int
	Sessions      int
}

// detectGajimAccountJID reads the primary account JID from Gajim's logs.db.
func detectGajimAccountJID(gajimDir string) string {
	dbPath := filepath.Join(gajimDir, "logs.db")
	if _, err := os.Stat(dbPath); err != nil {
		return ""
	}
	db, err := sql.Open("sqlite3", "file:"+dbPath+"?mode=ro&_busy_timeout=2000")
	if err != nil {
		return ""
	}
	defer db.Close()
	var jid string
	_ = db.QueryRow(`SELECT jid FROM account LIMIT 1`).Scan(&jid)
	return bareJID(jid)
}

// snapshotSQLite copies a SQLite DB (+ WAL/SHM if present) into a temp directory
// so we can read it safely without holding locks on a live Gajim instance.
func snapshotSQLite(src string) (tmpDir, dst string, err error) {
	if _, err := os.Stat(src); err != nil {
		return "", "", err
	}
	tmpDir, err = os.MkdirTemp("", "stanza-gajim-*")
	if err != nil {
		return "", "", err
	}
	base := filepath.Base(src)
	dst = filepath.Join(tmpDir, base)
	for _, suf := range []string{"", "-wal", "-shm"} {
		if _, serr := os.Stat(src + suf); serr == nil {
			if err := copyFile(src+suf, dst+suf); err != nil {
				os.RemoveAll(tmpDir)
				return "", "", err
			}
		}
	}
	return tmpDir, dst, nil
}

// ImportGajimHistory imports decrypted 1:1 messages, contacts, edits, replies,
// reactions, retractions, OOB media, OpenGraph previews, and MAM watermarks
// from Gajim's logs.db into Stanza's MsgStore. Safe to run while Gajim is open
// and idempotent across repeated runs.
func ImportGajimHistory(gajimDir string, store *MsgStore, cacheDir string) (GajimImportResult, error) {
	var res GajimImportResult
	tmpDir, snapPath, err := snapshotSQLite(filepath.Join(gajimDir, "logs.db"))
	if err != nil {
		return res, fmt.Errorf("open Gajim logs.db: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	db, err := sql.Open("sqlite3", "file:"+snapPath+"?_busy_timeout=5000")
	if err != nil {
		return res, err
	}
	defer db.Close()

	var accountPK int64
	if err := db.QueryRow(`SELECT pk, jid FROM account ORDER BY pk ASC LIMIT 1`).Scan(&accountPK, &res.AccountJID); err != nil {
		return res, fmt.Errorf("no account in Gajim logs.db: %w", err)
	}
	res.AccountJID = bareJID(res.AccountJID)

	// Load remote JID map.
	remotes := map[int64]string{}
	if rows, err := db.Query(`SELECT pk, jid FROM remote`); err == nil {
		for rows.Next() {
			var pk int64
			var j string
			if rows.Scan(&pk, &j) == nil {
				remotes[pk] = bareJID(j)
			}
		}
		rows.Close()
	}

	// Import contacts / display names.
	contactNames := map[string]string{}
	if rows, err := db.Query(`SELECT fk_remote_pk, COALESCE(custom_name,''), COALESCE(remote_name,''), COALESCE(fallback_name,''), COALESCE(avatar_sha,'')
		FROM contact WHERE fk_account_pk = ?`, accountPK); err == nil {
		for rows.Next() {
			var rpk int64
			var custom, remoteName, fallback, avatarSha string
			if rows.Scan(&rpk, &custom, &remoteName, &fallback, &avatarSha) != nil {
				continue
			}
			j := remotes[rpk]
			if j == "" {
				continue
			}
			name := firstNonEmpty(custom, remoteName, fallback)
			if name != "" {
				contactNames[j] = name
			}
			store.UpsertContact(StoredContact{
				JID:        j,
				Name:       custom,
				Nick:       firstNonEmpty(remoteName, fallback),
				AvatarHash: avatarSha,
			})
		}
		rows.Close()
	}

	// Index Gajim downloads directory for matching OOB / filetransfer files.
	downloadsDir := filepath.Join(gajimDir, "downloads")
	mediaDir := filepath.Join(cacheDir, "media")
	linksDir := filepath.Join(cacheDir, "links")
	_ = os.MkdirAll(mediaDir, 0o700)
	_ = os.MkdirAll(linksDir, 0o700)

	// Preload replies, OOBs, filetransfers, opengraph, receipts, displayed markers.
	type gajimReply struct {
		id string
		to string
	}
	replies := map[int64]gajimReply{}
	if rows, err := db.Query(`SELECT fk_message_pk, id, COALESCE("to",'') FROM reply`); err == nil {
		for rows.Next() {
			var mpk int64
			var r gajimReply
			if rows.Scan(&mpk, &r.id, &r.to) == nil {
				replies[mpk] = r
			}
		}
		rows.Close()
	}

	type gajimOOB struct {
		url  string
		desc string
	}
	oobs := map[int64]gajimOOB{}
	if rows, err := db.Query(`SELECT fk_message_pk, url, COALESCE(description,'') FROM oob`); err == nil {
		for rows.Next() {
			var mpk int64
			var o gajimOOB
			if rows.Scan(&mpk, &o.url, &o.desc) == nil {
				oobs[mpk] = o
			}
		}
		rows.Close()
	}

	type gajimFT struct {
		mediaType string
		name      string
		size      uint64
		width     uint32
		height    uint32
		path      string
	}
	fts := map[int64]gajimFT{}
	if rows, err := db.Query(`SELECT fk_message_pk, COALESCE(media_type,''), COALESCE(name,''), COALESCE(size,0), COALESCE(width,0), COALESCE(height,0), COALESCE(path,'') FROM filetransfer`); err == nil {
		for rows.Next() {
			var mpk int64
			var f gajimFT
			if rows.Scan(&mpk, &f.mediaType, &f.name, &f.size, &f.width, &f.height, &f.path) == nil {
				fts[mpk] = f
			}
		}
		rows.Close()
	}

	type gajimOG struct {
		about string
		title string
		desc  string
		img   []byte
	}
	ogs := map[int64]gajimOG{}
	if rows, err := db.Query(`SELECT fk_message_pk, about, title, COALESCE(description,''), image_bytes FROM opengraph`); err == nil {
		for rows.Next() {
			var mpk int64
			var o gajimOG
			if rows.Scan(&mpk, &o.about, &o.title, &o.desc, &o.img) == nil {
				ogs[mpk] = o
			}
		}
		rows.Close()
	}

	receipts := map[string]bool{} // chat+"\x00"+id
	if rows, err := db.Query(`SELECT fk_remote_pk, id FROM receipt WHERE fk_account_pk = ?`, accountPK); err == nil {
		for rows.Next() {
			var rpk int64
			var id string
			if rows.Scan(&rpk, &id) == nil {
				receipts[remotes[rpk]+"\x00"+id] = true
			}
		}
		rows.Close()
	}

	displayed := map[string]float64{} // chat -> latest displayed ts
	if rows, err := db.Query(`SELECT fk_remote_pk, MAX(timestamp) FROM displayed_marker WHERE fk_account_pk = ? AND fk_occupant_pk IS NULL GROUP BY fk_remote_pk`, accountPK); err == nil {
		for rows.Next() {
			var rpk int64
			var ts float64
			if rows.Scan(&rpk, &ts) == nil {
				displayed[remotes[rpk]] = ts
			}
		}
		rows.Close()
	}

	// Read all 1:1 messages (type = 1), oldest first.
	type rawMsg struct {
		pk           int64
		remoteJID    string
		direction    int
		ts           float64
		id           string
		stanzaID     string
		text         string
		encrypted    bool
		correctionID string
	}
	rows, err := db.Query(`SELECT m.pk, m.fk_remote_pk, m.direction, m.timestamp,
		COALESCE(m.id,''), COALESCE(m.stanza_id,''), COALESCE(m.text,''),
		(m.fk_encryption_pk IS NOT NULL), COALESCE(m.correction_id,'')
		FROM message m
		WHERE m.fk_account_pk = ? AND m.type = 1
		ORDER BY m.timestamp ASC, m.pk ASC`, accountPK)
	if err != nil {
		return res, fmt.Errorf("query Gajim messages: %w", err)
	}
	var originals []rawMsg
	var corrections []rawMsg
	for rows.Next() {
		var rm rawMsg
		var rpk int64
		if rows.Scan(&rm.pk, &rpk, &rm.direction, &rm.ts, &rm.id, &rm.stanzaID, &rm.text, &rm.encrypted, &rm.correctionID) != nil {
			continue
		}
		rm.remoteJID = remotes[rpk]
		if rm.remoteJID == "" {
			continue
		}
		if rm.correctionID != "" {
			corrections = append(corrections, rm)
		} else {
			originals = append(originals, rm)
		}
	}
	rows.Close()

	chatSet := map[string]bool{}
	msgTextByID := map[string]struct {
		sender string
		text   string
	}{}

	for _, rm := range originals {
		res.MessagesTotal++
		chatSet[rm.remoteJID] = true
		fromMe := rm.direction == 2
		sender := rm.remoteJID
		if fromMe {
			sender = res.AccountJID
		}
		tsSec := int64(math.Floor(rm.ts))
		tsMS := int64(math.Round(rm.ts * 1000))
		canonicalID := rm.id
		if canonicalID == "" {
			canonicalID = rm.stanzaID
		}
		if canonicalID == "" {
			canonicalID = fmt.Sprintf("gajim_%d", rm.pk)
		}

		status := StatusSent
		if fromMe {
			if dispTS, ok := displayed[rm.remoteJID]; ok && rm.ts <= dispTS {
				status = StatusRead
			} else if receipts[rm.remoteJID+"\x00"+rm.id] || (rm.stanzaID != "" && receipts[rm.remoteJID+"\x00"+rm.stanzaID]) {
				status = StatusDelivered
			}
		}

		m := Msg{
			ID:       canonicalID,
			StanzaID: rm.stanzaID,
			Chat:     rm.remoteJID,
			SentTS:   tsMS,
			Sender:   sender,
			FromMe:   fromMe,
			TS:       tsSec,
			Text:     rm.text,
			Status:   status,
			Meta: MsgMeta{
				Encrypted: rm.encrypted,
			},
		}
		if !fromMe {
			m.SenderName = contactNames[rm.remoteJID]
		}

		// Reply / Quote
		if rep, ok := replies[rm.pk]; ok && rep.id != "" {
			m.QuoteID = rep.id
			m.QuoteSender = bareJID(rep.to)
			if q, found := msgTextByID[rm.remoteJID+"\x00"+rep.id]; found {
				if m.QuoteSender == "" {
					m.QuoteSender = q.sender
				}
				m.QuoteText = q.text
			}
			m.Text = stripReplyFallback(m.Text)
		}

		// OOB / FileTransfer attachment
		var attURL, attMime, attName string
		var attSize uint64
		var attW, attH uint32
		var ftPath string
		if o, ok := oobs[rm.pk]; ok && o.url != "" {
			attURL = o.url
		}
		if ft, ok := fts[rm.pk]; ok {
			attMime, attName, attSize, attW, attH, ftPath = ft.mediaType, ft.name, ft.size, ft.width, ft.height, ft.path
		}
		// Detect bare aesgcm:// or http(s) media URLs when OOB is present
		if attURL != "" {
			if attName == "" {
				attName = fileNameFromURL(attURL)
			}
			if attMime == "" {
				attMime = mimeFromName(attName)
			}
			att := &AttachmentMeta{
				URL:       attURL,
				Mime:      attMime,
				FileName:  attName,
				Size:      attSize,
				Width:     attW,
				Height:    attH,
				Encrypted: strings.HasPrefix(strings.ToLower(attURL), "aesgcm://"),
			}
			m.Meta.Attachment = att
			m.Kind = kindForMime(attMime, attName)
			if strings.TrimSpace(m.Text) == strings.TrimSpace(attURL) {
				if m.Kind == "document" && attName != "" {
					m.Text = "📄 " + attName
				} else {
					m.Text = ""
				}
			}
			// Try locating cached file in Gajim's downloads folder.
			if localSrc := findGajimDownload(downloadsDir, ftPath, attURL, attName); localSrc != "" {
				dstName := safeName(canonicalID + "_" + firstNonEmpty(attName, filepath.Base(localSrc)))
				dstPath := filepath.Join(mediaDir, dstName)
				if _, serr := os.Stat(dstPath); serr != nil {
					if copyFile(localSrc, dstPath) == nil {
						res.MediaCopied++
					}
				}
				if _, serr := os.Stat(dstPath); serr == nil {
					m.Media = dstPath
					if att.Size == 0 {
						if st, err := os.Stat(dstPath); err == nil {
							att.Size = uint64(st.Size())
						}
					}
				}
			}
		}

		// OpenGraph link preview
		if og, ok := ogs[rm.pk]; ok && (og.title != "" || len(og.img) > 0) {
			imgPath := ""
			if len(og.img) > 0 {
				h := sha1.Sum([]byte(og.about))
				p := filepath.Join(linksDir, hex.EncodeToString(h[:])+".jpg")
				if _, serr := os.Stat(p); serr != nil {
					_ = os.WriteFile(p, og.img, 0o600)
				}
				imgPath = p
			}
			m.Meta.Preview = &LinkPreviewMeta{
				URL:       og.about,
				Title:     og.title,
				Desc:      og.desc,
				ImagePath: imgPath,
			}
		}

		if store.AddMessage(m, false) {
			res.MessagesAdded++
		}
		if name := contactNames[rm.remoteJID]; name != "" {
			store.SetChatName(rm.remoteJID, name)
		}
		msgTextByID[rm.remoteJID+"\x00"+canonicalID] = struct {
			sender string
			text   string
		}{sender: sender, text: m.Text}
		if rm.stanzaID != "" && rm.stanzaID != canonicalID {
			msgTextByID[rm.remoteJID+"\x00"+rm.stanzaID] = struct {
				sender string
				text   string
			}{sender: sender, text: m.Text}
		}
	}

	// Apply message corrections (edits).
	for _, cm := range corrections {
		if store.EditMessage(cm.remoteJID, cm.correctionID, cm.text, int64(cm.ts)) {
			res.Edits++
		}
	}

	// Apply reactions.
	if rows, err := db.Query(`SELECT fk_remote_pk, id, direction, emojis FROM reaction
		WHERE fk_account_pk = ? AND fk_occupant_pk IS NULL ORDER BY timestamp ASC`, accountPK); err == nil {
		for rows.Next() {
			var rpk int64
			var id, emojis string
			var dir int
			if rows.Scan(&rpk, &id, &dir, &emojis) != nil {
				continue
			}
			chat := remotes[rpk]
			if chat == "" {
				continue
			}
			sender := chat
			if dir == 2 {
				sender = res.AccountJID
			}
			emoji := strings.TrimSpace(strings.Split(emojis, ";")[0])
			if store.SetReaction(chat, id, sender, emoji) {
				res.Reactions++
			}
		}
		rows.Close()
	}

	// Apply retractions (deletes).
	if rows, err := db.Query(`SELECT fk_remote_pk, id FROM retraction
		WHERE fk_account_pk = ? AND fk_occupant_pk IS NULL`, accountPK); err == nil {
		for rows.Next() {
			var rpk int64
			var id string
			if rows.Scan(&rpk, &id) != nil {
				continue
			}
			if chat := remotes[rpk]; chat != "" {
				if store.DeleteMessage(chat, id) {
					res.Retractions++
				}
			}
		}
		rows.Close()
	}

	// Import MAM watermarks so Stanza only catches up from after Gajim's last sync.
	var maxMAMID string
	var maxMAMTS int64
	if rows, err := db.Query(`SELECT fk_remote_pk, COALESCE(to_stanza_id,''), COALESCE(to_stanza_ts,0)
		FROM mam_archive_state WHERE fk_account_pk = ?`, accountPK); err == nil {
		for rows.Next() {
			var rpk int64
			var sid string
			var ts float64
			if rows.Scan(&rpk, &sid, &ts) != nil {
				continue
			}
			tsInt := int64(math.Floor(ts))
			if chat := remotes[rpk]; chat != "" && sid != "" {
				store.SetMAMState(chat, sid, tsInt)
			}
			if sid != "" && tsInt > maxMAMTS {
				maxMAMTS = tsInt
				maxMAMID = sid
			}
		}
		rows.Close()
	}
	if maxMAMID != "" {
		store.SetMAMState("", maxMAMID, maxMAMTS)
	}

	res.Chats = len(chatSet)
	return res, nil
}

// ImportGajimOMEMO migrates Gajim's omemo_<jid>.db into Stanza's omemo.db.
// Refuses to run if a Gajim process is currently active (running two clients
// concurrently with the same OMEMO device ID corrupts Double Ratchet state).
func ImportGajimOMEMO(gajimDir, dataDir string) (GajimOMEMOImportResult, error) {
	var res GajimOMEMOImportResult
	if isGajimRunning() {
		return res, errors.New("Gajim appears to be running — quit Gajim completely before migrating OMEMO state to avoid Double Ratchet desync")
	}

	matches, err := filepath.Glob(filepath.Join(gajimDir, "omemo_*.db"))
	if err != nil || len(matches) == 0 {
		return res, fmt.Errorf("no omemo_*.db found in %s", gajimDir)
	}
	srcDB := matches[0]
	base := filepath.Base(srcDB)
	res.AccountJID = bareJID(strings.TrimSuffix(strings.TrimPrefix(base, "omemo_"), ".db"))

	tmpDir, snapPath, err := snapshotSQLite(srcDB)
	if err != nil {
		return res, fmt.Errorf("snapshot Gajim OMEMO DB: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	gajimDB, err := sql.Open("sqlite3", "file:"+snapPath+"?_busy_timeout=5000")
	if err != nil {
		return res, err
	}
	defer gajimDB.Close()

	// Backup existing Stanza omemo.db if present.
	dstPath := filepath.Join(dataDir, "omemo.db")
	if _, err := os.Stat(dstPath); err == nil {
		bak := fmt.Sprintf("%s.bak.%d", dstPath, time.Now().Unix())
		if err := copyFile(dstPath, bak); err != nil {
			return res, fmt.Errorf("backup existing omemo.db: %w", err)
		}
		_ = os.Remove(dstPath)
		_ = os.Remove(dstPath + "-wal")
		_ = os.Remove(dstPath + "-shm")
	}

	osStore, err := OpenOMEMOStore(dstPath)
	if err != nil {
		return res, err
	}
	defer osStore.Close()

	// 1. Secret (own device_id + identity keypair)
	var devID uint32
	var pubKey, privKey []byte
	if err := gajimDB.QueryRow(`SELECT device_id, public_key, private_key FROM secret LIMIT 1`).Scan(&devID, &pubKey, &privKey); err != nil {
		return res, fmt.Errorf("read Gajim OMEMO secret: %w", err)
	}
	if err := osStore.SetOwnIdentity(devID, pubKey, privKey); err != nil {
		return res, fmt.Errorf("validate/save own OMEMO identity: %w", err)
	}
	res.DeviceID = devID

	// 2. Identities + trust levels
	if rows, err := gajimDB.Query(`SELECT recipient_id, registration_id, public_key, COALESCE(timestamp,0), COALESCE(trust,2) FROM identities`); err == nil {
		for rows.Next() {
			var recip string
			var regID int64
			var pk []byte
			var ts int64
			var trust int
			if rows.Scan(&recip, &regID, &pk, &ts, &trust) != nil {
				continue
			}
			if err := osStore.ImportIdentity(bareJID(recip), uint32(regID), pk, ts, OMEMOTrust(trust)); err == nil {
				res.Identities++
			}
		}
		rows.Close()
	}

	// 3. PreKeys
	if rows, err := gajimDB.Query(`SELECT prekey_id, COALESCE(sent_to_server,0), record FROM prekeys`); err == nil {
		for rows.Next() {
			var id uint32
			var sent bool
			var rec []byte
			if rows.Scan(&id, &sent, &rec) != nil {
				continue
			}
			if err := osStore.ImportPreKey(id, sent, rec); err == nil {
				res.PreKeys++
			}
		}
		rows.Close()
	}

	// 4. Signed PreKeys
	if rows, err := gajimDB.Query(`SELECT prekey_id, record FROM signed_prekeys`); err == nil {
		for rows.Next() {
			var id uint32
			var rec []byte
			if rows.Scan(&id, &rec) != nil {
				continue
			}
			if err := osStore.ImportSignedPreKey(id, rec); err == nil {
				res.SignedPreKeys++
			}
		}
		rows.Close()
	}

	// 5. Double Ratchet Sessions
	if rows, err := gajimDB.Query(`SELECT recipient_id, device_id, record, COALESCE(timestamp,0), COALESCE(active,1) FROM sessions`); err == nil {
		for rows.Next() {
			var recip string
			var rid uint32
			var rec []byte
			var ts int64
			var active bool
			if rows.Scan(&recip, &rid, &rec, &ts, &active) != nil {
				continue
			}
			if err := osStore.ImportSession(bareJID(recip), rid, rec, ts, active); err == nil {
				res.Sessions++
			}
		}
		rows.Close()
	}

	return res, nil
}

func isGajimRunning() bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false
	}
	myPID := os.Getpid()
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == myPID {
			continue
		}
		b, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err != nil || len(b) == 0 {
			continue
		}
		cmdline := strings.ToLower(strings.ReplaceAll(string(b), "\x00", " "))
		// Match python .../gajim or direct gajim binary, excluding our own flags.
		if strings.Contains(cmdline, "import-gajim") {
			continue
		}
		for _, tok := range strings.Fields(cmdline) {
			base := filepath.Base(tok)
			if base == "gajim" || base == "gajim-bin" {
				return true
			}
		}
	}
	return false
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func stripReplyFallback(text string) string {
	lines := strings.Split(text, "\n")
	i := 0
	for i < len(lines) && strings.HasPrefix(lines[i], ">") {
		i++
	}
	if i == 0 || i >= len(lines) {
		return text
	}
	for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
		i++
	}
	if i >= len(lines) {
		return text
	}
	return strings.Join(lines[i:], "\n")
}

func fileNameFromURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	base := filepath.Base(u.Path)
	if base == "" || base == "." || base == "/" {
		return ""
	}
	if dec, err := url.PathUnescape(base); err == nil && dec != "" {
		return dec
	}
	return base
}

func mimeFromName(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if ext == "" {
		return "application/octet-stream"
	}
	if m := mime.TypeByExtension(ext); m != "" {
		m, _, _ = strings.Cut(m, ";")
		return m
	}
	switch ext {
	case ".webp":
		return "image/webp"
	case ".heic":
		return "image/heic"
	case ".opus", ".ogg":
		return "audio/ogg"
	case ".m4a":
		return "audio/mp4"
	case ".mkv":
		return "video/x-matroska"
	case ".mp4":
		return "video/mp4"
	}
	return "application/octet-stream"
}

func kindForMime(mt, name string) string {
	mt, _, _ = strings.Cut(strings.ToLower(mt), ";")
	switch {
	case strings.HasPrefix(mt, "image/"):
		return "image"
	case strings.HasPrefix(mt, "video/"):
		return "video"
	case strings.HasPrefix(mt, "audio/"):
		return "audio"
	}
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp":
		return "image"
	case ".mp4", ".webm", ".mkv", ".mov", ".m4v":
		return "video"
	case ".mp3", ".ogg", ".opus", ".m4a", ".wav", ".flac":
		return "audio"
	}
	return "document"
}

func findGajimDownload(downloadsDir, ftPath, rawURL, name string) string {
	if ftPath != "" {
		if _, err := os.Stat(ftPath); err == nil {
			return ftPath
		}
		if p := filepath.Join(downloadsDir, filepath.Base(ftPath)); fileExistsNonEmpty(p) {
			return p
		}
	}
	// Gajim names cached HTTP/AESGCM downloads with a hash of the URL + original filename.
	if name != "" {
		if p := filepath.Join(downloadsDir, name); fileExistsNonEmpty(p) {
			return p
		}
	}
	// Check Gajim's <stem>_<sha1-prefix><ext> convention by scanning downloads dir once if needed.
	entries, err := os.ReadDir(downloadsDir)
	if err != nil {
		return ""
	}
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	urlHash := ""
	if rawURL != "" {
		h := sha1.Sum([]byte(rawURL))
		urlHash = hex.EncodeToString(h[:])[:12]
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		en := e.Name()
		if (urlHash != "" && strings.Contains(en, urlHash)) || (name != "" && en == name) || (stem != "" && len(stem) >= 6 && strings.HasPrefix(en, stem+"_")) {
			p := filepath.Join(downloadsDir, en)
			if fileExistsNonEmpty(p) {
				return p
			}
		}
	}
	return ""
}

func fileExistsNonEmpty(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir() && st.Size() > 0
}

// copyReaderToFile writes r to dst atomically.
func copyReaderToFile(r io.Reader, dst string) error {
	tmp := dst + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}
