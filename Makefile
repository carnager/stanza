PREFIX ?= /usr/local

stanza: *.go go.mod go.sum qml/main.qml emoji/emoji.tsv assets/stanza.svg
	go build -trimpath -ldflags="-s -w" -o stanza .

install: stanza
	install -Dm755 stanza $(DESTDIR)$(PREFIX)/bin/stanza
	install -Dm644 stanza.desktop $(DESTDIR)$(PREFIX)/share/applications/stanza.desktop
	install -Dm644 assets/stanza.svg $(DESTDIR)$(PREFIX)/share/icons/hicolor/scalable/apps/stanza.svg

clean:
	rm -f stanza

.PHONY: install clean
