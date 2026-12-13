package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/xml"
	"net/url"
	"path/filepath"
	"testing"

	"go.mau.fi/libsignal/ecc"
	"go.mau.fi/libsignal/protocol"
	"go.mau.fi/libsignal/serialize"
	"google.golang.org/protobuf/proto"
	"mellium.im/xmpp/upload"
)

func TestOMEMORoundTrip(t *testing.T) {
	dir := t.TempDir()
	alice, err := OpenOMEMOStore(filepath.Join(dir, "alice.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer alice.Close()
	if err := alice.EnsureIdentity(); err != nil {
		t.Fatal(err)
	}

	bob, err := OpenOMEMOStore(filepath.Join(dir, "bob.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer bob.Close()
	if err := bob.EnsureIdentity(); err != nil {
		t.Fatal(err)
	}

	// Simulate PEP bundle exchange: Bob publishes bundle XML, Alice parses & builds session.
	bobBundleXML, err := BuildOwnOMEMOBundleXML(bob)
	if err != nil {
		t.Fatal(err)
	}
	rawBundle, err := xml.Marshal(bobBundleXML)
	if err != nil {
		t.Fatal(err)
	}
	var decodedBundleXML xmlOMEMOBundle
	if err := xml.Unmarshal(rawBundle, &decodedBundleXML); err != nil {
		t.Fatal(err)
	}
	bobBundle, err := ParseOMEMOBundle(bob.DeviceID(), decodedBundleXML)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	if err := alice.BuildSessionFromBundle(ctx, "bob@example.org", bobBundle); err != nil {
		t.Fatalf("BuildSessionFromBundle: %v", err)
	}

	// Alice -> Bob (PreKeySignalMessage)
	enc1, err := alice.EncryptForDevices(ctx, "Hello Bob! 🔐", []struct {
		JID      string
		DeviceID uint32
	}{{JID: "bob@example.org", DeviceID: bob.DeviceID()}})
	if err != nil {
		t.Fatalf("Alice encrypt 1: %v", err)
	}
	if len(enc1.Keys) != 1 || !enc1.Keys[0].PreKey {
		t.Fatalf("expected 1 PreKey entry, got %+v", enc1.Keys)
	}

	// Marshal/Unmarshal XML wire format.
	wire, err := xml.Marshal(enc1.ToXML())
	if err != nil {
		t.Fatal(err)
	}
	var parsedXML xmlOMEMOEncrypted
	if err := xml.Unmarshal(wire, &parsedXML); err != nil {
		t.Fatal(err)
	}
	parsedEnc, err := ParseOMEMOEncrypted(parsedXML)
	if err != nil {
		t.Fatal(err)
	}

	plain1, isKT, err := bob.DecryptOMEMO(ctx, "alice@example.org", parsedEnc)
	if err != nil || isKT {
		t.Fatalf("Bob decrypt 1: err=%v isKT=%v", err, isKT)
	}
	if plain1 != "Hello Bob! 🔐" {
		t.Fatalf("got %q, want %q", plain1, "Hello Bob! 🔐")
	}

	// Bob -> Alice (SignalMessage on established ratchet)
	enc2, err := bob.EncryptForDevices(ctx, "Hi Alice, ratchet works!", []struct {
		JID      string
		DeviceID uint32
	}{{JID: "alice@example.org", DeviceID: alice.DeviceID()}})
	if err != nil {
		t.Fatalf("Bob encrypt 2: %v", err)
	}
	if enc2.Keys[0].PreKey {
		t.Fatalf("expected normal SignalMessage after session established")
	}
	plain2, _, err := alice.DecryptOMEMO(ctx, "bob@example.org", enc2)
	if err != nil {
		t.Fatalf("Alice decrypt 2: %v", err)
	}
	if plain2 != "Hi Alice, ratchet works!" {
		t.Fatalf("got %q", plain2)
	}

	// KeyTransportElement (empty payload)
	kt, err := alice.EncryptForDevices(ctx, "", []struct {
		JID      string
		DeviceID uint32
	}{{JID: "bob@example.org", DeviceID: bob.DeviceID()}})
	if err != nil {
		t.Fatal(err)
	}
	_, isKT, err = bob.DecryptOMEMO(ctx, "alice@example.org", kt)
	if err != nil || !isKT {
		t.Fatalf("KeyTransport decrypt failed: err=%v isKT=%v", err, isKT)
	}
}

func TestOMEMOProtoImport(t *testing.T) {
	dir := t.TempDir()
	st, err := OpenOMEMOStore(filepath.Join(dir, "omemo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.EnsureIdentity(); err != nil {
		t.Fatal(err)
	}

	kp, err := ecc.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	pub := kp.PublicKey().Serialize()
	priv := kp.PrivateKey().Serialize()
	id := uint32(42)
	pkProto, err := proto.Marshal(&serialize.PreKeyRecordStructure{
		Id:         &id,
		PublicKey:  pub,
		PrivateKey: priv[:],
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ImportPreKey(42, true, pkProto); err != nil {
		t.Fatalf("ImportPreKey: %v", err)
	}
	loaded, err := st.LoadPreKey(context.Background(), 42)
	if err != nil {
		t.Fatalf("LoadPreKey: %v", err)
	}
	if !bytes.Equal(loaded.KeyPair().PublicKey().Serialize(), pub) {
		t.Fatalf("prekey public key mismatch")
	}

	// Test importing a protobuf SessionStructure (as written by Gajim's omemo-dr).
	ver := uint32(3)
	reg := uint32(999)
	idx := uint32(0)
	rk := make([]byte, 32)
	ck := make([]byte, 32)
	_, _ = rand.Read(rk)
	_, _ = rand.Read(ck)
	ratchetKP, err := ecc.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	rPriv := ratchetKP.PrivateKey().Serialize()
	sessProto, err := proto.Marshal(&serialize.RecordStructure{
		CurrentSession: &serialize.SessionStructure{
			SessionVersion:       &ver,
			LocalIdentityPublic:  st.GetIdentityKeyPair().PublicKey().Serialize(),
			RemoteIdentityPublic: pub,
			RootKey:              rk,
			AliceBaseKey:         pub,
			RemoteRegistrationId: &reg,
			LocalRegistrationId:  &reg,
			SenderChain: &serialize.SessionStructure_Chain{
				SenderRatchetKey:        ratchetKP.PublicKey().Serialize(),
				SenderRatchetKeyPrivate: rPriv[:],
				ChainKey: &serialize.SessionStructure_Chain_ChainKey{
					Index: &idx,
					Key:   ck,
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ImportSession("bob@example.org", 12345, sessProto, 1700000000, true); err != nil {
		t.Fatalf("ImportSession: %v", err)
	}
	has, err := st.ContainsSession(context.Background(), protocol.NewSignalAddress("bob@example.org", 12345))
	if err != nil || !has {
		t.Fatalf("expected imported session to exist: has=%v err=%v", has, err)
	}
}

func TestAESGCMRoundTrip(t *testing.T) {
	plain := []byte("secret xmpp image payload bytes 1234567890")
	ct, iv, key, err := EncryptAESGCM(plain)
	if err != nil {
		t.Fatal(err)
	}
	u, err := MakeAESGCMURL("https://upload.example.org/files/photo.jpg", iv, key)
	if err != nil {
		t.Fatal(err)
	}
	httpsURL, gotIV, gotKey, err := ParseAESGCMURL(u)
	if err != nil {
		t.Fatal(err)
	}
	if httpsURL != "https://upload.example.org/files/photo.jpg" {
		t.Fatalf("unexpected httpsURL: %s", httpsURL)
	}
	dec, err := DecryptAESGCM(ct, gotIV, gotKey)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dec, plain) {
		t.Fatalf("plaintext mismatch")
	}

	// Legacy 16-byte IV compatibility (48-byte fragment).
	iv16 := make([]byte, 16)
	_, _ = rand.Read(iv16)
	block, _ := aes.NewCipher(key)
	gcm16, _ := cipher.NewGCMWithNonceSize(block, 16)
	ct16 := gcm16.Seal(nil, iv16, plain, nil)
	u16, _ := MakeAESGCMURL("https://upload.example.org/files/old.jpg", iv16, key)
	_, gotIV16, gotKey16, err := ParseAESGCMURL(u16)
	if err != nil {
		t.Fatal(err)
	}
	dec16, err := DecryptAESGCM(ct16, gotIV16, gotKey16)
	if err != nil || !bytes.Equal(dec16, plain) {
		t.Fatalf("legacy 16-byte IV decrypt failed: err=%v", err)
	}
}

func TestUploadSlotNilHeader(t *testing.T) {
	putURL, _ := url.Parse("https://upload.example.org/put/photo.png")
	getURL, _ := url.Parse("https://upload.example.org/get/photo.png")
	slot := upload.Slot{PutURL: putURL, GetURL: getURL} // Header is nil, as returned when server sends no <header>
	req, err := buildUploadPutRequest(context.Background(), slot, []byte("abc"), "application/octet-stream")
	if err != nil {
		t.Fatalf("buildUploadPutRequest: %v", err)
	}
	if req.Header.Get("Content-Type") != "application/octet-stream" || req.ContentLength != 3 {
		t.Fatalf("unexpected request headers/length: %+v %d", req.Header, req.ContentLength)
	}
}
