package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"go.mau.fi/libsignal/ecc"
	groupRecord "go.mau.fi/libsignal/groups/state/record"
	"go.mau.fi/libsignal/keys/chain"
	"go.mau.fi/libsignal/keys/identity"
	"go.mau.fi/libsignal/keys/message"
	"go.mau.fi/libsignal/protocol"
	"go.mau.fi/libsignal/serialize"
	"go.mau.fi/libsignal/state/record"
	"go.mau.fi/libsignal/util/optional"
	"google.golang.org/protobuf/proto"
)

// OMEMOTrust matches Gajim / omemo-dr's OMEMOTrust enum values 1:1.
type OMEMOTrust int

const (
	TrustUntrusted OMEMOTrust = 0
	TrustVerified  OMEMOTrust = 1
	TrustUndecided OMEMOTrust = 2
	TrustBlind     OMEMOTrust = 3
)

func (t OMEMOTrust) String() string {
	switch t {
	case TrustVerified:
		return "verified"
	case TrustBlind:
		return "trusted"
	case TrustUndecided:
		return "undecided"
	default:
		return "untrusted"
	}
}

type OMEMOIdentityInfo struct {
	JID         string
	DeviceID    uint32
	PublicKey   []byte
	Fingerprint string
	Trust       OMEMOTrust
}

// OMEMOStore persists OMEMO 0.3 cryptographic state in SQLite (omemo.db) and
// implements go.mau.fi/libsignal/state/store.SignalProtocol.
type OMEMOStore struct {
	db         *sql.DB
	mu         sync.Mutex
	serializer *serialize.Serializer

	deviceID uint32
	identity *identity.KeyPair
}

func OpenOMEMOStore(path string) (*OMEMOStore, error) {
	db, err := sql.Open("sqlite3", "file:"+path+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
CREATE TABLE IF NOT EXISTS secret (
	device_id   INTEGER NOT NULL,
	public_key  BLOB NOT NULL,
	private_key BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS identities (
	recipient_id    TEXT NOT NULL,
	registration_id INTEGER NOT NULL DEFAULT 0,
	public_key      BLOB NOT NULL,
	timestamp       INTEGER NOT NULL DEFAULT 0,
	trust           INTEGER NOT NULL DEFAULT 3,
	PRIMARY KEY (recipient_id, public_key)
);
CREATE TABLE IF NOT EXISTS prekeys (
	prekey_id      INTEGER PRIMARY KEY,
	sent_to_server INTEGER NOT NULL DEFAULT 0,
	record         BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS signed_prekeys (
	prekey_id INTEGER PRIMARY KEY,
	timestamp INTEGER NOT NULL DEFAULT 0,
	record    BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
	recipient_id TEXT NOT NULL,
	device_id    INTEGER NOT NULL,
	record       BLOB NOT NULL,
	timestamp    INTEGER NOT NULL DEFAULT 0,
	active       INTEGER NOT NULL DEFAULT 1,
	PRIMARY KEY (recipient_id, device_id)
);
CREATE TABLE IF NOT EXISTS devices (
	jid       TEXT NOT NULL,
	device_id INTEGER NOT NULL,
	active    INTEGER NOT NULL DEFAULT 1,
	PRIMARY KEY (jid, device_id)
);
`)
	if err != nil {
		db.Close()
		return nil, err
	}
	ser := serialize.NewProtoBufSerializer()
	ser.PreKeyRecord = fixedPreKeySerializer{inner: ser.PreKeyRecord}
	ser.SignedPreKeyRecord = fixedSignedPreKeySerializer{inner: ser.SignedPreKeyRecord}
	s := &OMEMOStore{
		db:         db,
		serializer: ser,
	}
	if err := s.loadOwnIdentity(); err != nil && !errors.Is(err, sql.ErrNoRows) {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *OMEMOStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db.Close()
}

func (s *OMEMOStore) Serializer() *serialize.Serializer { return s.serializer }

func (s *OMEMOStore) HasIdentity() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.identity != nil && s.deviceID != 0
}

func (s *OMEMOStore) loadOwnIdentity() error {
	var devID uint32
	var pubBytes, privBytes []byte
	err := s.db.QueryRow(`SELECT device_id, public_key, private_key FROM secret LIMIT 1`).Scan(&devID, &pubBytes, &privBytes)
	if err != nil {
		return err
	}
	kp, err := decodeIdentityKeyPair(pubBytes, privBytes)
	if err != nil {
		return err
	}
	s.deviceID = devID
	s.identity = kp
	return nil
}

// EnsureIdentity initializes a fresh OMEMO device ID, identity keypair, signed
// prekey, and 100 one-time prekeys if not already present.
func (s *OMEMOStore) EnsureIdentity() error {
	s.mu.Lock()
	has := s.identity != nil && s.deviceID != 0
	s.mu.Unlock()
	if !has {
		kp, err := ecc.GenerateKeyPair()
		if err != nil {
			return err
		}
		devID := randomDeviceID()
		pub := kp.PublicKey().Serialize()
		priv := kp.PrivateKey().Serialize()
		if err := s.SetOwnIdentity(devID, pub, priv[:]); err != nil {
			return err
		}
	}
	if err := s.EnsureSignedPreKey(); err != nil {
		return err
	}
	return s.EnsurePreKeys(100)
}

func randomDeviceID() uint32 {
	var b [4]byte
	_, _ = rand.Read(b[:])
	// OMEMO device IDs are 31-bit positive integers (1..2^31-1).
	v := binary.BigEndian.Uint32(b[:]) & 0x7fffffff
	if v == 0 {
		v = 1
	}
	return v
}

func (s *OMEMOStore) SetOwnIdentity(deviceID uint32, pubKey, privKey []byte) error {
	kp, err := decodeIdentityKeyPair(pubKey, privKey)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`DELETE FROM secret`)
	if err != nil {
		return err
	}
	priv := kp.PrivateKey().Serialize()
	_, err = s.db.Exec(`INSERT INTO secret(device_id, public_key, private_key) VALUES(?,?,?)`,
		deviceID, kp.PublicKey().Serialize(), priv[:])
	if err != nil {
		return err
	}
	s.deviceID = deviceID
	s.identity = kp
	return nil
}

func decodeIdentityKeyPair(pubBytes, privBytes []byte) (*identity.KeyPair, error) {
	pub, err := decodePublicKey(pubBytes)
	if err != nil {
		return nil, fmt.Errorf("decode identity public key: %w", err)
	}
	if len(privBytes) != 32 {
		return nil, fmt.Errorf("invalid identity private key length: %d", len(privBytes))
	}
	var privArr [32]byte
	copy(privArr[:], privBytes)
	priv := ecc.NewDjbECPrivateKey(privArr)
	return identity.NewKeyPair(identity.NewKey(pub), priv), nil
}

func decodePublicKey(b []byte) (ecc.ECPublicKeyable, error) {
	switch len(b) {
	case 33:
		return ecc.DecodePoint(b, 0)
	case 32:
		var arr [32]byte
		copy(arr[:], b)
		return ecc.NewDjbECPublicKey(arr), nil
	default:
		return nil, fmt.Errorf("unexpected curve25519 public key length: %d", len(b))
	}
}

func (s *OMEMOStore) DeviceID() uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deviceID
}

func (s *OMEMOStore) OwnFingerprint() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.identity == nil {
		return ""
	}
	return formatFingerprint(s.identity.PublicKey().Serialize())
}

func formatFingerprint(pub []byte) string {
	if len(pub) == 33 && pub[0] == ecc.DjbType {
		pub = pub[1:]
	}
	h := hex.EncodeToString(pub)
	var parts []string
	for i := 0; i < len(h); i += 8 {
		end := min(i+8, len(h))
		parts = append(parts, h[i:end])
	}
	return strings.Join(parts, " ")
}

// ---- PreKey & SignedPreKey generation ----

func (s *OMEMOStore) EnsureSignedPreKey() error {
	ctx := context.Background()
	existing, _ := s.LoadSignedPreKeys(ctx)
	if len(existing) > 0 {
		return nil
	}
	kp, err := ecc.GenerateKeyPair()
	if err != nil {
		return err
	}
	idKP := s.GetIdentityKeyPair()
	if idKP == nil {
		return errors.New("no own identity keypair")
	}
	sig := ecc.CalculateSignature(idKP.PrivateKey(), kp.PublicKey().Serialize())
	spk := record.NewSignedPreKey(1, time.Now().Unix(), kp, sig, s.serializer.SignedPreKeyRecord)
	return s.StoreSignedPreKey(ctx, 1, spk)
}

func (s *OMEMOStore) EnsurePreKeys(target int) error {
	s.mu.Lock()
	var count int
	var maxID uint32
	_ = s.db.QueryRow(`SELECT COUNT(*), COALESCE(MAX(prekey_id), 0) FROM prekeys`).Scan(&count, &maxID)
	s.mu.Unlock()
	if count >= target {
		return nil
	}
	ctx := context.Background()
	need := target - count
	for i := 0; i < need; i++ {
		maxID++
		if maxID == 0 || maxID > 0x00ffffff {
			maxID = 1
		}
		kp, err := ecc.GenerateKeyPair()
		if err != nil {
			return err
		}
		pk := record.NewPreKey(maxID, kp, s.serializer.PreKeyRecord)
		if err := s.StorePreKey(ctx, maxID, pk); err != nil {
			return err
		}
	}
	return nil
}

func (s *OMEMOStore) AllPreKeys() ([]*record.PreKey, error) {
	s.mu.Lock()
	rows, err := s.db.Query(`SELECT record FROM prekeys ORDER BY prekey_id ASC`)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	var blobs [][]byte
	for rows.Next() {
		var b []byte
		if rows.Scan(&b) == nil {
			blobs = append(blobs, append([]byte(nil), b...))
		}
	}
	rows.Close()
	s.mu.Unlock()

	var out []*record.PreKey
	for _, b := range blobs {
		if pk, err := record.NewPreKeyFromBytes(b, s.serializer.PreKeyRecord); err == nil {
			out = append(out, pk)
		}
	}
	return out, nil
}

func (s *OMEMOStore) LatestSignedPreKey() (*record.SignedPreKey, error) {
	s.mu.Lock()
	var b []byte
	err := s.db.QueryRow(`SELECT record FROM signed_prekeys ORDER BY prekey_id DESC LIMIT 1`).Scan(&b)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return record.NewSignedPreKeyFromBytes(b, s.serializer.SignedPreKeyRecord)
}

// ---- Remote device list tracking ----

func (s *OMEMOStore) SetDevices(jid string, deviceIDs []uint32) {
	jid = bareJID(jid)
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = s.db.Exec(`UPDATE devices SET active = 0 WHERE jid = ?`, jid)
	for _, id := range deviceIDs {
		if id == 0 {
			continue
		}
		_, _ = s.db.Exec(`INSERT INTO devices(jid, device_id, active) VALUES(?,?,1)
			ON CONFLICT(jid, device_id) DO UPDATE SET active = 1`, jid, id)
	}
}

func (s *OMEMOStore) ActiveDevices(jid string) []uint32 {
	jid = bareJID(jid)
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT device_id FROM devices WHERE jid = ? AND active = 1 ORDER BY device_id ASC`, jid)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []uint32
	for rows.Next() {
		var id uint32
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out
}

func (s *OMEMOStore) IdentitiesFor(jid string) []OMEMOIdentityInfo {
	jid = bareJID(jid)
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT registration_id, public_key, trust FROM identities WHERE recipient_id = ? ORDER BY timestamp DESC`, jid)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []OMEMOIdentityInfo
	for rows.Next() {
		var rid uint32
		var pk []byte
		var tr int
		if rows.Scan(&rid, &pk, &tr) == nil {
			out = append(out, OMEMOIdentityInfo{
				JID:         jid,
				DeviceID:    rid,
				PublicKey:   pk,
				Fingerprint: formatFingerprint(pk),
				Trust:       OMEMOTrust(tr),
			})
		}
	}
	return out
}

// ---- store.SignalProtocol implementation ----

func (s *OMEMOStore) GetIdentityKeyPair() *identity.KeyPair {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.identity
}

func (s *OMEMOStore) GetLocalRegistrationID() uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deviceID
}

func (s *OMEMOStore) SaveIdentity(_ context.Context, address *protocol.SignalAddress, identityKey *identity.Key) error {
	if address == nil || identityKey == nil {
		return nil
	}
	jid := bareJID(address.Name())
	pub := identityKey.Serialize()
	s.mu.Lock()
	defer s.mu.Unlock()
	// BTBV (Blind Trust Before Verification): trust new keys automatically unless
	// a verified identity already exists for this recipient.
	var verifiedCount int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM identities WHERE recipient_id = ? AND trust = ?`, jid, TrustVerified).Scan(&verifiedCount)
	trust := TrustBlind
	if verifiedCount > 0 {
		trust = TrustUndecided
	}
	_, err := s.db.Exec(`INSERT INTO identities(recipient_id, registration_id, public_key, timestamp, trust)
		VALUES(?,?,?,?,?)
		ON CONFLICT(recipient_id, public_key) DO UPDATE SET
			registration_id = CASE WHEN excluded.registration_id != 0 THEN excluded.registration_id ELSE identities.registration_id END,
			timestamp = excluded.timestamp`,
		jid, address.DeviceID(), pub, time.Now().Unix(), trust)
	return err
}

func (s *OMEMOStore) IsTrustedIdentity(_ context.Context, address *protocol.SignalAddress, identityKey *identity.Key) (bool, error) {
	if address == nil || identityKey == nil {
		return false, nil
	}
	jid := bareJID(address.Name())
	pub := identityKey.Serialize()
	s.mu.Lock()
	defer s.mu.Unlock()
	var trust int
	err := s.db.QueryRow(`SELECT trust FROM identities WHERE recipient_id = ? AND public_key = ?`, jid, pub).Scan(&trust)
	if errors.Is(err, sql.ErrNoRows) {
		// BTBV: new keys are trusted unless user has manually verified this contact.
		var verifiedCount int
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM identities WHERE recipient_id = ? AND trust = ?`, jid, TrustVerified).Scan(&verifiedCount)
		return verifiedCount == 0, nil
	}
	if err != nil {
		return false, err
	}
	return OMEMOTrust(trust) == TrustVerified || OMEMOTrust(trust) == TrustBlind, nil
}

func (s *OMEMOStore) LoadPreKey(_ context.Context, preKeyID uint32) (*record.PreKey, error) {
	s.mu.Lock()
	var b []byte
	err := s.db.QueryRow(`SELECT record FROM prekeys WHERE prekey_id = ?`, preKeyID).Scan(&b)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return record.NewPreKeyFromBytes(b, s.serializer.PreKeyRecord)
}

func (s *OMEMOStore) StorePreKey(_ context.Context, preKeyID uint32, preKeyRecord *record.PreKey) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT INTO prekeys(prekey_id, sent_to_server, record) VALUES(?, 0, ?)
		ON CONFLICT(prekey_id) DO UPDATE SET record = excluded.record`, preKeyID, preKeyRecord.Serialize())
	return err
}

func (s *OMEMOStore) ContainsPreKey(_ context.Context, preKeyID uint32) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM prekeys WHERE prekey_id = ?`, preKeyID).Scan(&n)
	return n > 0, err
}

func (s *OMEMOStore) RemovePreKey(_ context.Context, preKeyID uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM prekeys WHERE prekey_id = ?`, preKeyID)
	return err
}

func (s *OMEMOStore) LoadSignedPreKey(_ context.Context, signedPreKeyID uint32) (*record.SignedPreKey, error) {
	s.mu.Lock()
	var b []byte
	err := s.db.QueryRow(`SELECT record FROM signed_prekeys WHERE prekey_id = ?`, signedPreKeyID).Scan(&b)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return record.NewSignedPreKeyFromBytes(b, s.serializer.SignedPreKeyRecord)
}

func (s *OMEMOStore) LoadSignedPreKeys(_ context.Context) ([]*record.SignedPreKey, error) {
	s.mu.Lock()
	rows, err := s.db.Query(`SELECT record FROM signed_prekeys ORDER BY prekey_id ASC`)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	var blobs [][]byte
	for rows.Next() {
		var b []byte
		if rows.Scan(&b) == nil {
			blobs = append(blobs, append([]byte(nil), b...))
		}
	}
	rows.Close()
	s.mu.Unlock()

	var out []*record.SignedPreKey
	for _, b := range blobs {
		if spk, err := record.NewSignedPreKeyFromBytes(b, s.serializer.SignedPreKeyRecord); err == nil {
			out = append(out, spk)
		}
	}
	return out, nil
}

func (s *OMEMOStore) StoreSignedPreKey(_ context.Context, signedPreKeyID uint32, rec *record.SignedPreKey) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT INTO signed_prekeys(prekey_id, timestamp, record) VALUES(?,?,?)
		ON CONFLICT(prekey_id) DO UPDATE SET timestamp = excluded.timestamp, record = excluded.record`,
		signedPreKeyID, rec.Timestamp(), rec.Serialize())
	return err
}

func (s *OMEMOStore) ContainsSignedPreKey(_ context.Context, signedPreKeyID uint32) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM signed_prekeys WHERE prekey_id = ?`, signedPreKeyID).Scan(&n)
	return n > 0, err
}

func (s *OMEMOStore) RemoveSignedPreKey(_ context.Context, signedPreKeyID uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM signed_prekeys WHERE prekey_id = ?`, signedPreKeyID)
	return err
}

func (s *OMEMOStore) LoadSession(_ context.Context, address *protocol.SignalAddress) (*record.Session, error) {
	jid := bareJID(address.Name())
	s.mu.Lock()
	var b []byte
	err := s.db.QueryRow(`SELECT record FROM sessions WHERE recipient_id = ? AND device_id = ?`, jid, address.DeviceID()).Scan(&b)
	s.mu.Unlock()
	if errors.Is(err, sql.ErrNoRows) {
		return record.NewSession(s.serializer.Session, s.serializer.State), nil
	}
	if err != nil {
		return nil, err
	}
	return record.NewSessionFromBytes(b, s.serializer.Session, s.serializer.State)
}

func (s *OMEMOStore) GetSubDeviceSessions(_ context.Context, name string) ([]uint32, error) {
	jid := bareJID(name)
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT device_id FROM sessions WHERE recipient_id = ? AND active = 1`, jid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uint32
	for rows.Next() {
		var id uint32
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out, nil
}

func (s *OMEMOStore) StoreSession(_ context.Context, address *protocol.SignalAddress, rec *record.Session) error {
	jid := bareJID(address.Name())
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT INTO sessions(recipient_id, device_id, record, timestamp, active) VALUES(?,?,?,?,1)
		ON CONFLICT(recipient_id, device_id) DO UPDATE SET record = excluded.record, timestamp = excluded.timestamp, active = 1`,
		jid, address.DeviceID(), rec.Serialize(), time.Now().Unix())
	return err
}

func (s *OMEMOStore) ContainsSession(_ context.Context, address *protocol.SignalAddress) (bool, error) {
	jid := bareJID(address.Name())
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM sessions WHERE recipient_id = ? AND device_id = ? AND active = 1`, jid, address.DeviceID()).Scan(&n)
	return n > 0, err
}

func (s *OMEMOStore) DeleteSession(_ context.Context, address *protocol.SignalAddress) error {
	jid := bareJID(address.Name())
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM sessions WHERE recipient_id = ? AND device_id = ?`, jid, address.DeviceID())
	return err
}

func (s *OMEMOStore) DeleteAllSessions(_ context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM sessions`)
	return err
}

// SenderKey stubs (unused in 1:1 OMEMO 0.3, required by store.SignalProtocol).
func (s *OMEMOStore) StoreSenderKey(_ context.Context, _ *protocol.SenderKeyName, _ *groupRecord.SenderKey) error {
	return nil
}

func (s *OMEMOStore) LoadSenderKey(_ context.Context, _ *protocol.SenderKeyName) (*groupRecord.SenderKey, error) {
	return groupRecord.NewSenderKey(s.serializer.SenderKeyRecord, s.serializer.SenderKeyState), nil
}

// ---- Gajim / omemo-dr LocalStorageProtocol.proto importers ----

func (s *OMEMOStore) ImportIdentity(jid string, regID uint32, pubKey []byte, ts int64, trust OMEMOTrust) error {
	pub, err := decodePublicKey(pubKey)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`INSERT INTO identities(recipient_id, registration_id, public_key, timestamp, trust) VALUES(?,?,?,?,?)
		ON CONFLICT(recipient_id, public_key) DO UPDATE SET registration_id = excluded.registration_id, trust = excluded.trust, timestamp = excluded.timestamp`,
		bareJID(jid), regID, pub.Serialize(), ts, int(trust))
	return err
}

func (s *OMEMOStore) ImportPreKey(id uint32, sent bool, protoBytes []byte) error {
	var pb serialize.PreKeyRecordStructure
	if err := proto.Unmarshal(protoBytes, &pb); err != nil {
		return err
	}
	pk, err := record.NewPreKeyFromStruct(&record.PreKeyStructure{
		ID:         pb.GetId(),
		PublicKey:  stripDjbPrefix(pb.GetPublicKey()),
		PrivateKey: pb.GetPrivateKey(),
	}, s.serializer.PreKeyRecord)
	if err != nil {
		return err
	}
	sentInt := 0
	if sent {
		sentInt = 1
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`INSERT INTO prekeys(prekey_id, sent_to_server, record) VALUES(?,?,?)
		ON CONFLICT(prekey_id) DO UPDATE SET sent_to_server = excluded.sent_to_server, record = excluded.record`,
		id, sentInt, pk.Serialize())
	return err
}

func (s *OMEMOStore) ImportSignedPreKey(id uint32, protoBytes []byte) error {
	var pb serialize.SignedPreKeyRecordStructure
	if err := proto.Unmarshal(protoBytes, &pb); err != nil {
		return err
	}
	spk, err := record.NewSignedPreKeyFromStruct(&record.SignedPreKeyStructure{
		ID:         pb.GetId(),
		PublicKey:  stripDjbPrefix(pb.GetPublicKey()),
		PrivateKey: pb.GetPrivateKey(),
		Signature:  pb.GetSignature(),
		Timestamp:  int64(pb.GetTimestamp()),
	}, s.serializer.SignedPreKeyRecord)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`INSERT INTO signed_prekeys(prekey_id, timestamp, record) VALUES(?,?,?)
		ON CONFLICT(prekey_id) DO UPDATE SET timestamp = excluded.timestamp, record = excluded.record`,
		id, spk.Timestamp(), spk.Serialize())
	return err
}

// go.mau.fi/libsignal's NewPreKey/NewSignedPreKey store 33-byte Serialize()
// public keys (0x05 + 32B) while New*FromStruct passes PublicKey directly to
// NewDjbECPublicKey (expecting 32B). Wrapping the serializer strips 0x05 cleanly.
func stripDjbPrefix(b []byte) []byte {
	if len(b) == 33 && b[0] == ecc.DjbType {
		return b[1:]
	}
	return b
}

type fixedPreKeySerializer struct{ inner record.PreKeySerializer }

func (f fixedPreKeySerializer) Serialize(pk *record.PreKeyStructure) []byte {
	cp := *pk
	cp.PublicKey = stripDjbPrefix(cp.PublicKey)
	return f.inner.Serialize(&cp)
}

func (f fixedPreKeySerializer) Deserialize(b []byte) (*record.PreKeyStructure, error) {
	st, err := f.inner.Deserialize(b)
	if err != nil {
		return nil, err
	}
	st.PublicKey = stripDjbPrefix(st.PublicKey)
	return st, nil
}

type fixedSignedPreKeySerializer struct{ inner record.SignedPreKeySerializer }

func (f fixedSignedPreKeySerializer) Serialize(spk *record.SignedPreKeyStructure) []byte {
	cp := *spk
	cp.PublicKey = stripDjbPrefix(cp.PublicKey)
	return f.inner.Serialize(&cp)
}

func (f fixedSignedPreKeySerializer) Deserialize(b []byte) (*record.SignedPreKeyStructure, error) {
	st, err := f.inner.Deserialize(b)
	if err != nil {
		return nil, err
	}
	st.PublicKey = stripDjbPrefix(st.PublicKey)
	return st, nil
}

func (s *OMEMOStore) ImportSession(jid string, deviceID uint32, protoBytes []byte, ts int64, active bool) error {
	var pb serialize.RecordStructure
	if err := proto.Unmarshal(protoBytes, &pb); err != nil {
		return err
	}
	st := &record.SessionStructure{
		SessionState: convertProtoSessionState(pb.GetCurrentSession()),
	}
	for _, prev := range pb.GetPreviousSessions() {
		if ps := convertProtoSessionState(prev); ps != nil {
			st.PreviousStates = append(st.PreviousStates, ps)
		}
	}
	if st.SessionState == nil {
		return errors.New("empty currentSession in protobuf record")
	}
	sess, err := record.NewSessionFromStructure(st, s.serializer.Session, s.serializer.State)
	if err != nil {
		return err
	}
	activeInt := 0
	if active {
		activeInt = 1
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`INSERT INTO sessions(recipient_id, device_id, record, timestamp, active) VALUES(?,?,?,?,?)
		ON CONFLICT(recipient_id, device_id) DO UPDATE SET record = excluded.record, timestamp = excluded.timestamp, active = excluded.active`,
		bareJID(jid), deviceID, sess.Serialize(), ts, activeInt)
	if err == nil && active {
		_, _ = s.db.Exec(`INSERT INTO devices(jid, device_id, active) VALUES(?,?,1)
			ON CONFLICT(jid, device_id) DO UPDATE SET active = 1`, bareJID(jid), deviceID)
	}
	return err
}

func ensureDjb33(b, fallback []byte) []byte {
	if len(b) == 33 && b[0] == ecc.DjbType {
		return b
	}
	if len(b) == 32 {
		out := make([]byte, 33)
		out[0] = ecc.DjbType
		copy(out[1:], b)
		return out
	}
	if len(fallback) == 33 {
		return fallback
	}
	out := make([]byte, 33)
	out[0] = ecc.DjbType
	return out
}

func convertProtoSessionState(pb *serialize.SessionStructure) *record.StateStructure {
	if pb == nil || len(pb.GetLocalIdentityPublic()) == 0 || len(pb.GetRemoteIdentityPublic()) == 0 || pb.GetSenderChain() == nil {
		return nil
	}
	localPub := ensureDjb33(pb.GetLocalIdentityPublic(), nil)
	remotePub := ensureDjb33(pb.GetRemoteIdentityPublic(), nil)
	st := &record.StateStructure{
		SessionVersion:       int(pb.GetSessionVersion()),
		LocalIdentityPublic:  localPub,
		RemoteIdentityPublic: remotePub,
		RootKey:              pb.GetRootKey(),
		PreviousCounter:      pb.GetPreviousCounter(),
		SenderChain:          convertProtoChain(pb.GetSenderChain()),
		RemoteRegistrationID: pb.GetRemoteRegistrationId(),
		LocalRegistrationID:  pb.GetLocalRegistrationId(),
		NeedsRefresh:         pb.GetNeedsRefresh(),
		SenderBaseKey:        ensureDjb33(pb.GetAliceBaseKey(), localPub),
	}
	for _, rc := range pb.GetReceiverChains() {
		if c := convertProtoChain(rc); c != nil {
			st.ReceiverChains = append(st.ReceiverChains, c)
		}
	}
	if ppk := pb.GetPendingPreKey(); ppk != nil {
		var pkID *optional.Uint32
		if ppk.PreKeyId != nil {
			pkID = optional.NewOptionalUint32(ppk.GetPreKeyId())
		}
		st.PendingPreKey = &record.PendingPreKeyStructure{
			PreKeyID:       pkID,
			SignedPreKeyID: uint32(ppk.GetSignedPreKeyId()),
			BaseKey:        ppk.GetBaseKey(),
		}
	}
	return st
}

func convertProtoChain(pb *serialize.SessionStructure_Chain) *record.ChainStructure {
	if pb == nil {
		return nil
	}
	c := &record.ChainStructure{
		SenderRatchetKeyPublic:  pb.GetSenderRatchetKey(),
		SenderRatchetKeyPrivate: pb.GetSenderRatchetKeyPrivate(),
	}
	if ck := pb.GetChainKey(); ck != nil {
		c.ChainKey = &chain.KeyStructure{
			Index: ck.GetIndex(),
			Key:   ck.GetKey(),
		}
	}
	for _, mk := range pb.GetMessageKeys() {
		c.MessageKeys = append(c.MessageKeys, &message.KeysStructure{
			Index:     mk.GetIndex(),
			CipherKey: mk.GetCipherKey(),
			MacKey:    mk.GetMacKey(),
			IV:        mk.GetIv(),
		})
	}
	return c
}
