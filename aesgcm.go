package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
)

// ParseAESGCMURL converts an XEP-0454 aesgcm:// URL into the underlying https://
// download URL plus its IV (12 or 16 bytes) and AES-256 key (32 bytes).
func ParseAESGCMURL(raw string) (httpsURL string, iv, key []byte, err error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", nil, nil, err
	}
	if !strings.EqualFold(u.Scheme, "aesgcm") {
		return "", nil, nil, errors.New("not an aesgcm URL")
	}
	frag := strings.TrimSpace(u.Fragment)
	rawFrag, err := hex.DecodeString(frag)
	if err != nil {
		return "", nil, nil, fmt.Errorf("invalid aesgcm fragment hex: %w", err)
	}
	switch len(rawFrag) {
	case 44: // 12-byte IV + 32-byte key (standard XEP-0454)
		iv = rawFrag[:12]
		key = rawFrag[12:]
	case 48: // 16-byte IV + 32-byte key (legacy Conversations/Gajim)
		iv = rawFrag[:16]
		key = rawFrag[16:]
	default:
		return "", nil, nil, fmt.Errorf("unexpected aesgcm fragment length: %d bytes", len(rawFrag))
	}
	u.Scheme = "https"
	u.Fragment = ""
	return u.String(), iv, key, nil
}

// MakeAESGCMURL converts an https:// upload URL plus IV and key into an aesgcm:// URL.
func MakeAESGCMURL(httpsURL string, iv, key []byte) (string, error) {
	u, err := url.Parse(httpsURL)
	if err != nil {
		return "", err
	}
	u.Scheme = "aesgcm"
	u.Fragment = hex.EncodeToString(iv) + hex.EncodeToString(key)
	return u.String(), nil
}

// EncryptAESGCM encrypts plaintext with AES-256-GCM using a fresh 12-byte IV
// and 32-byte key (XEP-0454 standard).
func EncryptAESGCM(plaintext []byte) (ciphertext, iv, key []byte, err error) {
	iv = make([]byte, 12)
	key = make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, iv); err != nil {
		return nil, nil, nil, err
	}
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, nil, nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, nil, err
	}
	return gcm.Seal(nil, iv, plaintext, nil), iv, key, nil
}

// DecryptAESGCM decrypts XEP-0454 ciphertext using a 12-byte or 16-byte IV and
// 32-byte AES-256 key.
func DecryptAESGCM(ciphertext, iv, key []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	var gcm cipher.AEAD
	if len(iv) == 12 {
		gcm, err = cipher.NewGCM(block)
	} else {
		gcm, err = cipher.NewGCMWithNonceSize(block, len(iv))
	}
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, iv, ciphertext, nil)
}
