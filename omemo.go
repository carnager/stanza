package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"go.mau.fi/libsignal/keys/identity"
	"go.mau.fi/libsignal/keys/prekey"
	"go.mau.fi/libsignal/protocol"
	"go.mau.fi/libsignal/session"
	"go.mau.fi/libsignal/util/optional"
)

const (
	nsOMEMO           = "eu.siacs.conversations.axolotl"
	nsOMEMODeviceList = "eu.siacs.conversations.axolotl.devicelist"
	nsOMEMOBundleBase = "eu.siacs.conversations.axolotl.bundles:"
	nsEME             = "urn:xmpp:eme:0"
	nsHints           = "urn:xmpp:hints"
)

// OMEMOBundle represents a remote device's PEP key bundle.
type OMEMOBundle struct {
	DeviceID         uint32
	IdentityKey      []byte
	SignedPreKeyID   uint32
	SignedPreKeyPub  []byte
	SignedPreKeySig  []byte
	PreKeys          map[uint32][]byte
}

// OMEMOKeyEntry is one <key rid="..." prekey="true">base64</key> element.
type OMEMOKeyEntry struct {
	RID    uint32
	PreKey bool
	Data   []byte
}

// OMEMOEncrypted is the parsed <encrypted xmlns="eu.siacs.conversations.axolotl"> element.
type OMEMOEncrypted struct {
	SID     uint32
	Keys    []OMEMOKeyEntry
	IV      []byte
	Payload []byte
}

// XML wire structs for OMEMO 0.3.
type xmlOMEMOEncrypted struct {
	XMLName xml.Name        `xml:"eu.siacs.conversations.axolotl encrypted"`
	Header  xmlOMEMOHeader  `xml:"header"`
	Payload string          `xml:"payload,omitempty"`
}

type xmlOMEMOHeader struct {
	SID  uint32        `xml:"sid,attr"`
	Keys []xmlOMEMOKey `xml:"key"`
	IV   string        `xml:"iv"`
}

type xmlOMEMOKey struct {
	RID    uint32 `xml:"rid,attr"`
	PreKey bool   `xml:"prekey,attr,omitempty"`
	Body   string `xml:",chardata"`
}

type xmlOMEMODeviceList struct {
	XMLName xml.Name         `xml:"eu.siacs.conversations.axolotl list"`
	Devices []xmlOMEMODevice `xml:"device"`
}

type xmlOMEMODevice struct {
	ID uint32 `xml:"id,attr"`
}

type xmlOMEMOBundle struct {
	XMLName          xml.Name          `xml:"eu.siacs.conversations.axolotl bundle"`
	SignedPreKeyPub  xmlSignedPreKey   `xml:"signedPreKeyPublic"`
	SignedPreKeySig  string            `xml:"signedPreKeySignature"`
	IdentityKey      string            `xml:"identityKey"`
	PreKeys          xmlPreKeysWrapper `xml:"prekeys"`
}

type xmlSignedPreKey struct {
	ID   uint32 `xml:"signedPreKeyId,attr"`
	Body string `xml:",chardata"`
}

type xmlPreKeysWrapper struct {
	PreKeys []xmlPreKeyPublic `xml:"preKeyPublic"`
}

type xmlPreKeyPublic struct {
	ID   uint32 `xml:"preKeyId,attr"`
	Body string `xml:",chardata"`
}

func (e *OMEMOEncrypted) ToXML() xmlOMEMOEncrypted {
	out := xmlOMEMOEncrypted{
		Header: xmlOMEMOHeader{
			SID: e.SID,
			IV:  base64.StdEncoding.EncodeToString(e.IV),
		},
	}
	for _, k := range e.Keys {
		out.Header.Keys = append(out.Header.Keys, xmlOMEMOKey{
			RID:    k.RID,
			PreKey: k.PreKey,
			Body:   base64.StdEncoding.EncodeToString(k.Data),
		})
	}
	if len(e.Payload) > 0 {
		out.Payload = base64.StdEncoding.EncodeToString(e.Payload)
	}
	return out
}

func ParseOMEMOEncrypted(x xmlOMEMOEncrypted) (*OMEMOEncrypted, error) {
	iv, err := decodeB64(x.Header.IV)
	if err != nil {
		return nil, fmt.Errorf("decode omemo iv: %w", err)
	}
	var payload []byte
	if strings.TrimSpace(x.Payload) != "" {
		payload, err = decodeB64(x.Payload)
		if err != nil {
			return nil, fmt.Errorf("decode omemo payload: %w", err)
		}
	}
	out := &OMEMOEncrypted{
		SID:     x.Header.SID,
		IV:      iv,
		Payload: payload,
	}
	for _, k := range x.Header.Keys {
		data, err := decodeB64(k.Body)
		if err != nil {
			continue
		}
		out.Keys = append(out.Keys, OMEMOKeyEntry{
			RID:    k.RID,
			PreKey: k.PreKey,
			Data:   data,
		})
	}
	return out, nil
}

func ParseOMEMOBundle(deviceID uint32, x xmlOMEMOBundle) (*OMEMOBundle, error) {
	ik, err := decodeB64(x.IdentityKey)
	if err != nil {
		return nil, fmt.Errorf("decode bundle identityKey: %w", err)
	}
	spk, err := decodeB64(x.SignedPreKeyPub.Body)
	if err != nil {
		return nil, fmt.Errorf("decode bundle signedPreKeyPublic: %w", err)
	}
	sig, err := decodeB64(x.SignedPreKeySig)
	if err != nil {
		return nil, fmt.Errorf("decode bundle signedPreKeySignature: %w", err)
	}
	pks := map[uint32][]byte{}
	for _, pk := range x.PreKeys.PreKeys {
		if b, err := decodeB64(pk.Body); err == nil {
			pks[pk.ID] = b
		}
	}
	if len(pks) == 0 {
		return nil, errors.New("bundle contains no prekeys")
	}
	return &OMEMOBundle{
		DeviceID:        deviceID,
		IdentityKey:     ik,
		SignedPreKeyID:  x.SignedPreKeyPub.ID,
		SignedPreKeyPub: spk,
		SignedPreKeySig: sig,
		PreKeys:         pks,
	}, nil
}

func BuildOwnOMEMOBundleXML(store *OMEMOStore) (xmlOMEMOBundle, error) {
	idKP := store.GetIdentityKeyPair()
	if idKP == nil {
		return xmlOMEMOBundle{}, errors.New("OMEMO identity not initialized")
	}
	spk, err := store.LatestSignedPreKey()
	if err != nil {
		return xmlOMEMOBundle{}, err
	}
	pks, err := store.AllPreKeys()
	if err != nil {
		return xmlOMEMOBundle{}, err
	}
	sig := spk.Signature()
	out := xmlOMEMOBundle{
		SignedPreKeyPub: xmlSignedPreKey{
			ID:   spk.ID(),
			Body: base64.StdEncoding.EncodeToString(spk.KeyPair().PublicKey().Serialize()),
		},
		SignedPreKeySig: base64.StdEncoding.EncodeToString(sig[:]),
		IdentityKey:     base64.StdEncoding.EncodeToString(idKP.PublicKey().Serialize()),
	}
	for _, pk := range pks {
		out.PreKeys.PreKeys = append(out.PreKeys.PreKeys, xmlPreKeyPublic{
			ID:   pk.ID().Value,
			Body: base64.StdEncoding.EncodeToString(pk.KeyPair().PublicKey().Serialize()),
		})
	}
	return out, nil
}

func decodeB64(s string) ([]byte, error) {
	s = strings.Join(strings.Fields(s), "")
	return base64.StdEncoding.DecodeString(s)
}

// BuildSessionFromBundle establishes a Signal v3 Double Ratchet session from a
// remote device's PEP OMEMO bundle.
func (s *OMEMOStore) BuildSessionFromBundle(ctx context.Context, jid string, b *OMEMOBundle) error {
	jid = bareJID(jid)
	ikPub, err := decodePublicKey(b.IdentityKey)
	if err != nil {
		return fmt.Errorf("bundle identity key: %w", err)
	}
	spkPub, err := decodePublicKey(b.SignedPreKeyPub)
	if err != nil {
		return fmt.Errorf("bundle signed prekey: %w", err)
	}
	if len(b.SignedPreKeySig) != 64 {
		return fmt.Errorf("bundle signature invalid length: %d", len(b.SignedPreKeySig))
	}
	var sigArr [64]byte
	copy(sigArr[:], b.SignedPreKeySig)

	// Pick one prekey from the bundle.
	var pkID uint32
	var pkBytes []byte
	for id, raw := range b.PreKeys {
		pkID, pkBytes = id, raw
		break
	}
	pkPub, err := decodePublicKey(pkBytes)
	if err != nil {
		return fmt.Errorf("bundle prekey %d: %w", pkID, err)
	}

	addr := protocol.NewSignalAddress(jid, b.DeviceID)
	bundle := prekey.NewBundle(
		b.DeviceID,
		b.DeviceID,
		optional.NewOptionalUint32(pkID),
		b.SignedPreKeyID,
		pkPub,
		spkPub,
		sigArr,
		identity.NewKey(ikPub),
	)
	builder := session.NewBuilderFromSignal(s, addr, s.serializer)
	return builder.ProcessBundle(ctx, bundle)
}

// EncryptForDevices encrypts plaintext for the given target (jid, deviceID)
// pairs using OMEMO 0.3 (AES-128-GCM, 12-byte IV, 32-byte key+tag wrapped per
// device). Caller should ensure sessions exist for each target device.
func (s *OMEMOStore) EncryptForDevices(ctx context.Context, plaintext string, targets []struct {
	JID      string
	DeviceID uint32
}) (*OMEMOEncrypted, error) {
	if !s.HasIdentity() {
		return nil, errors.New("OMEMO identity not initialized")
	}
	aesKey := make([]byte, 16)
	iv := make([]byte, 12)
	if _, err := io.ReadFull(rand.Reader, aesKey); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(rand.Reader, iv); err != nil {
		return nil, err
	}

	var keyAndTag []byte
	var ciphertext []byte
	if plaintext != "" {
		block, err := aes.NewCipher(aesKey)
		if err != nil {
			return nil, err
		}
		gcm, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		sealed := gcm.Seal(nil, iv, []byte(plaintext), nil)
		// Standard OMEMO 0.3: <payload> is ciphertext without tag; GCM tag (16B)
		// is appended to the 16B AES key inside each encrypted <key>.
		tagStart := len(sealed) - gcm.Overhead()
		ciphertext = sealed[:tagStart]
		tag := sealed[tagStart:]
		keyAndTag = make([]byte, 0, len(aesKey)+len(tag))
		keyAndTag = append(keyAndTag, aesKey...)
		keyAndTag = append(keyAndTag, tag...)
	} else {
		// KeyTransportElement (session healing / empty payload)
		keyAndTag = aesKey
	}

	enc := &OMEMOEncrypted{
		SID:     s.DeviceID(),
		IV:      iv,
		Payload: ciphertext,
	}
	for _, tgt := range targets {
		addr := protocol.NewSignalAddress(bareJID(tgt.JID), tgt.DeviceID)
		has, _ := s.ContainsSession(ctx, addr)
		if !has {
			continue
		}
		builder := session.NewBuilderFromSignal(s, addr, s.serializer)
		c := session.NewCipher(builder, addr)
		msg, err := c.Encrypt(ctx, keyAndTag)
		if err != nil {
			continue
		}
		enc.Keys = append(enc.Keys, OMEMOKeyEntry{
			RID:    tgt.DeviceID,
			PreKey: msg.Type() == protocol.PREKEY_TYPE,
			Data:   msg.Serialize(),
		})
	}
	if len(enc.Keys) == 0 {
		return nil, errors.New("no trusted OMEMO sessions available for recipient")
	}
	return enc, nil
}

// DecryptOMEMO decrypts an incoming OMEMO 0.3 element addressed to our device.
// Returns ("", true, nil) for KeyTransportElement messages (empty payload).
func (s *OMEMOStore) DecryptOMEMO(ctx context.Context, senderJID string, enc *OMEMOEncrypted) (plaintext string, isKeyTransport bool, err error) {
	if !s.HasIdentity() {
		return "", false, errors.New("OMEMO identity not initialized")
	}
	myID := s.DeviceID()
	var ourKey *OMEMOKeyEntry
	for i := range enc.Keys {
		if enc.Keys[i].RID == myID {
			ourKey = &enc.Keys[i]
			break
		}
	}
	if ourKey == nil {
		return "", false, fmt.Errorf("message not encrypted for our OMEMO device (%d)", myID)
	}

	addr := protocol.NewSignalAddress(bareJID(senderJID), enc.SID)
	builder := session.NewBuilderFromSignal(s, addr, s.serializer)
	c := session.NewCipher(builder, addr)

	var unwrapped []byte
	if ourKey.PreKey {
		pkMsg, perr := protocol.NewPreKeySignalMessageFromBytes(ourKey.Data, s.serializer.PreKeySignalMessage, s.serializer.SignalMessage)
		if perr != nil {
			return "", false, fmt.Errorf("parse PreKeySignalMessage: %w", perr)
		}
		unwrapped, err = c.DecryptMessage(ctx, pkMsg)
	} else {
		sMsg, serr := protocol.NewSignalMessageFromBytes(ourKey.Data, s.serializer.SignalMessage)
		if serr == nil {
			unwrapped, err = c.Decrypt(ctx, sMsg)
		} else {
			// Some clients omit prekey="true" on PreKeySignalMessage; fall back cleanly.
			pkMsg, perr := protocol.NewPreKeySignalMessageFromBytes(ourKey.Data, s.serializer.PreKeySignalMessage, s.serializer.SignalMessage)
			if perr != nil {
				return "", false, fmt.Errorf("parse SignalMessage: %w", serr)
			}
			unwrapped, err = c.DecryptMessage(ctx, pkMsg)
		}
	}
	if err != nil {
		return "", false, fmt.Errorf("signal decrypt from %s/%d: %w", senderJID, enc.SID, err)
	}

	if len(enc.Payload) == 0 {
		return "", true, nil
	}

	// Unwrapped key is either:
	//   32 bytes = 16-byte AES-128 key + 16-byte GCM auth tag (standard OMEMO 0.3)
	//   16 bytes = 16-byte AES-128 key (GCM auth tag appended to <payload>, rare legacy)
	var aesKey, sealed []byte
	switch len(unwrapped) {
	case 32:
		aesKey = unwrapped[:16]
		sealed = make([]byte, 0, len(enc.Payload)+16)
		sealed = append(sealed, enc.Payload...)
		sealed = append(sealed, unwrapped[16:]...)
	case 16:
		aesKey = unwrapped
		sealed = enc.Payload
	default:
		return "", false, fmt.Errorf("unexpected unwrapped OMEMO key length: %d", len(unwrapped))
	}

	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return "", false, err
	}
	var gcm cipher.AEAD
	if len(enc.IV) == 12 {
		gcm, err = cipher.NewGCM(block)
	} else {
		gcm, err = cipher.NewGCMWithNonceSize(block, len(enc.IV))
	}
	if err != nil {
		return "", false, err
	}
	plain, err := gcm.Open(nil, enc.IV, sealed, nil)
	if err != nil {
		return "", false, fmt.Errorf("AES-GCM open: %w", err)
	}
	return string(plain), false, nil
}

func omemoBundleNode(deviceID uint32) string {
	return nsOMEMOBundleBase + strconv.FormatUint(uint64(deviceID), 10)
}
