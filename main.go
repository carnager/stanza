// Stanza — a native Qt6 XMPP desktop client with OMEMO encryption.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	qt "github.com/mappu/miqt/qt6"
	_ "github.com/mattn/go-sqlite3"
)

func xdgDir(env, fallback string) string {
	if d := os.Getenv(env); d != "" {
		return filepath.Join(d, "stanza")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, fallback, "stanza")
}

func defaultGajimDir() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "gajim")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local/share/gajim")
}

func main() {
	importGajim := flag.Bool("import-gajim", false, "import decrypted chat history and downloads from Gajim (read-only)")
	importOMEMO := flag.Bool("import-gajim-omemo", false, "migrate Gajim OMEMO identity, trust, prekeys, and sessions (stop Gajim permanently first!)")
	gajimDir := flag.String("gajim-dir", defaultGajimDir(), "path to Gajim data directory")
	flag.Parse()

	dataDir := xdgDir("XDG_DATA_HOME", ".local/share")
	cacheDir := xdgDir("XDG_CACHE_HOME", ".cache")
	for _, d := range []string{dataDir, cacheDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			fatal(err)
		}
	}

	ms, err := OpenMsgStore(filepath.Join(dataDir, "messages.db"))
	if err != nil {
		fatal(err)
	}

	if *importGajim || *importOMEMO {
		if *importGajim {
			res, err := ImportGajimHistory(*gajimDir, ms, cacheDir)
			if err != nil {
				fatal(err)
			}
			fmt.Printf("Imported Gajim history for %s: %d chats, %d messages (%d new), %d edits, %d reactions, %d media files\n",
				res.AccountJID, res.Chats, res.MessagesTotal, res.MessagesAdded, res.Edits, res.Reactions, res.MediaCopied)
		}
		if *importOMEMO {
			res, err := ImportGajimOMEMO(*gajimDir, dataDir)
			if err != nil {
				fatal(err)
			}
			fmt.Printf("Migrated Gajim OMEMO for %s (device %d): %d identities, %d prekeys, %d signed prekeys, %d sessions\n",
				res.AccountJID, res.DeviceID, res.Identities, res.PreKeys, res.SignedPreKeys, res.Sessions)
		}
		ms.Close()
		return
	}

	// our QML styles everything itself; the Basic style keeps menus/dialogs
	// from mixing in colours from the system widget theme
	if os.Getenv("QT_QUICK_CONTROLS_STYLE") == "" {
		os.Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	}
	qapp := qt.NewQApplication(os.Args)
	qt.QCoreApplication_SetApplicationName("Stanza")
	qt.QGuiApplication_SetDesktopFileName("stanza")
	iconPath := installIcon(cacheDir)
	qt.QGuiApplication_SetWindowIcon(qt.NewQIcon4(iconPath))

	av := NewAvatars(cacheDir)
	app := NewApp(qapp, ms, av, NewEmojiDB(dataDir), dataDir, cacheDir, *gajimDir)
	app.set("messageSound", qt.QUrl_FromLocalFile(messageSoundPath(dataDir, cacheDir)).ToString())
	xc, err := NewXMPP(dataDir, cacheDir, ms, app)
	if err != nil {
		fatal(err)
	}
	app.xmpp = xc
	app.iconPath = iconPath
	app.EnableTray()
	app.portal = NewPortal()
	app.set("portalOK", app.portal != nil)
	xc.avatars = av
	app.links = NewLinks(ms, cacheDir)
	xc.links = app.links
	av.xmpp = xc
	go av.Run()
	app.Start()
	if j := os.Getenv("STANZA_OPEN"); j != "" {
		app.openChat(j)
	}
	if os.Getenv("STANZA_OFFLINE") == "" {
		go xc.Start()
	}

	code := qt.QApplication_Exec()
	xc.Stop()
	ms.Close()
	os.Exit(code)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "stanza:", err)
	os.Exit(1)
}
