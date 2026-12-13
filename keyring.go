package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/godbus/dbus/v5"
)

// AccountCredentials holds the XMPP JID and password.
// The JID lives in ~/.local/share/stanza/account.json; the password is stored
// in the desktop Secret Service (org.freedesktop.secrets) when available, with
// a 0600 fallback file only if no keyring daemon is running.
type AccountCredentials struct {
	JID      string `json:"jid"`
	Password string `json:"password,omitempty"`
}

const (
	secretBus     = "org.freedesktop.secrets"
	secretPath    = dbus.ObjectPath("/org/freedesktop/secrets")
	secretService = "org.freedesktop.Secret.Service"
	secretColl    = "org.freedesktop.Secret.Collection"
	secretItem    = "org.freedesktop.Secret.Item"
	secretSession = "org.freedesktop.Secret.Session"
	defaultColl   = dbus.ObjectPath("/org/freedesktop/secrets/aliases/default")
)

type dbusSecret struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

func accountFile(dataDir string) string { return filepath.Join(dataDir, "account.json") }
func secretFallbackFile(dataDir string) string {
	return filepath.Join(dataDir, "credentials.secret")
}

func LoadCredentials(dataDir string) (AccountCredentials, error) {
	if envJID := strings.TrimSpace(os.Getenv("STANZA_JID")); envJID != "" {
		return AccountCredentials{JID: bareJID(envJID), Password: os.Getenv("STANZA_PASSWORD")}, nil
	}
	raw, err := os.ReadFile(accountFile(dataDir))
	if err != nil {
		return AccountCredentials{}, err
	}
	var ac AccountCredentials
	if err := json.Unmarshal(raw, &ac); err != nil {
		return AccountCredentials{}, err
	}
	ac.JID = bareJID(ac.JID)
	if ac.JID == "" {
		return AccountCredentials{}, errors.New("empty JID")
	}
	if pw, err := keyringGet(ac.JID); err == nil && pw != "" {
		ac.Password = pw
		return ac, nil
	}
	if b, err := os.ReadFile(secretFallbackFile(dataDir)); err == nil {
		ac.Password = strings.TrimRight(string(b), "\r\n")
	}
	if ac.Password == "" {
		return ac, errors.New("password not found in keyring")
	}
	return ac, nil
}

func SaveCredentials(dataDir string, ac AccountCredentials) error {
	ac.JID = bareJID(ac.JID)
	meta, _ := json.Marshal(struct {
		JID string `json:"jid"`
	}{JID: ac.JID})
	if err := os.WriteFile(accountFile(dataDir), meta, 0o600); err != nil {
		return err
	}
	if err := keyringSet(ac.JID, ac.Password); err == nil {
		_ = os.Remove(secretFallbackFile(dataDir))
		return nil
	}
	return os.WriteFile(secretFallbackFile(dataDir), []byte(ac.Password), 0o600)
}

func ClearCredentials(dataDir, jid string) {
	if jid != "" {
		_ = keyringDelete(bareJID(jid))
	}
	_ = os.Remove(accountFile(dataDir))
	_ = os.Remove(secretFallbackFile(dataDir))
}

func secretAttrs(jid string) map[string]string {
	return map[string]string{
		"application": "stanza",
		"service":     "xmpp",
		"jid":         bareJID(jid),
	}
}

func openSecretSession() (*dbus.Conn, dbus.ObjectPath, error) {
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil, "", err
	}
	svc := conn.Object(secretBus, secretPath)
	var out dbus.Variant
	var sess dbus.ObjectPath
	if err := svc.Call(secretService+".OpenSession", 0, "plain", dbus.MakeVariant("")).Store(&out, &sess); err != nil {
		return nil, "", err
	}
	return conn, sess, nil
}

func closeSecretSession(conn *dbus.Conn, sess dbus.ObjectPath) {
	if conn != nil && sess != "" {
		_ = conn.Object(secretBus, sess).Call(secretSession+".Close", 0).Err
	}
}

func keyringGet(jid string) (string, error) {
	conn, sess, err := openSecretSession()
	if err != nil {
		return "", err
	}
	defer closeSecretSession(conn, sess)
	svc := conn.Object(secretBus, secretPath)
	var unlocked, locked []dbus.ObjectPath
	if err := svc.Call(secretService+".SearchItems", 0, secretAttrs(jid)).Store(&unlocked, &locked); err != nil {
		return "", err
	}
	items := append(unlocked, locked...)
	if len(items) == 0 {
		return "", os.ErrNotExist
	}
	if len(unlocked) == 0 {
		var u []dbus.ObjectPath
		var prompt dbus.ObjectPath
		_ = svc.Call(secretService+".Unlock", 0, items[:1]).Store(&u, &prompt)
	}
	var sec dbusSecret
	if err := conn.Object(secretBus, items[0]).Call(secretItem+".GetSecret", 0, sess).Store(&sec); err != nil {
		return "", err
	}
	return string(sec.Value), nil
}

func keyringSet(jid, password string) error {
	conn, sess, err := openSecretSession()
	if err != nil {
		return err
	}
	defer closeSecretSession(conn, sess)
	svc := conn.Object(secretBus, secretPath)
	var u []dbus.ObjectPath
	var prompt dbus.ObjectPath
	_ = svc.Call(secretService+".Unlock", 0, []dbus.ObjectPath{defaultColl}).Store(&u, &prompt)

	props := map[string]dbus.Variant{
		"org.freedesktop.Secret.Item.Label":      dbus.MakeVariant("Stanza XMPP (" + jid + ")"),
		"org.freedesktop.Secret.Item.Attributes": dbus.MakeVariant(secretAttrs(jid)),
	}
	sec := dbusSecret{
		Session:     sess,
		Parameters:  []byte{},
		Value:       []byte(password),
		ContentType: "text/plain",
	}
	var itemPath, p dbus.ObjectPath
	return conn.Object(secretBus, defaultColl).Call(secretColl+".CreateItem", 0, props, sec, true).Store(&itemPath, &p)
}

func keyringDelete(jid string) error {
	conn, sess, err := openSecretSession()
	if err != nil {
		return err
	}
	defer closeSecretSession(conn, sess)
	svc := conn.Object(secretBus, secretPath)
	var unlocked, locked []dbus.ObjectPath
	if err := svc.Call(secretService+".SearchItems", 0, secretAttrs(jid)).Store(&unlocked, &locked); err != nil {
		return err
	}
	for _, item := range append(unlocked, locked...) {
		var prompt dbus.ObjectPath
		_ = conn.Object(secretBus, item).Call(secretItem+".Delete", 0).Store(&prompt)
	}
	return nil
}
