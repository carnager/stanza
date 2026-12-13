# Stanza

A native Linux XMPP desktop client with OMEMO encryption: pure Go with [`mellium.im/xmpp`](https://mellium.im/) for XMPP, [`go.mau.fi/libsignal`](https://pkg.go.dev/go.mau.fi/libsignal) for OMEMO (`eu.siacs.conversations.axolotl`), and Qt 6 / QtQuick (via [`miqt`](https://github.com/mappu/miqt)) for the UI. No Electron, no web view, no external daemon.

## Features

- Direct XMPP sign-in (JID + password stored via D-Bus Secret Service keyring) with StartTLS, SCRAM-SHA-256/SHA-1/PLAIN, automatic reconnect, and `XEP-0199` ping keepalive
- End-to-end **OMEMO 0.3** (`eu.siacs.conversations.axolotl`) encryption enabled by default per chat (compatible with Gajim, Conversations, Dino, Monal), with BTBV trust and per-chat encryption toggle
- **Gajim migration:**
  - `./stanza --import-gajim` (read-only, safe while Gajim is open, idempotent) imports decrypted history, edits, replies, reactions, retractions, cached downloads, and MAM watermarks from `~/.local/share/gajim/logs.db`
  - `./stanza --import-gajim-omemo` (opt-in one-way cutover; close Gajim permanently first) migrates Gajim's OMEMO identity, trust decisions, prekeys, and Double Ratchet sessions so contacts don't see a new untrusted device
- Message Carbons (`XEP-0280`), MAM catch-up (`XEP-0313`), Delivery Receipts (`XEP-0184`), Chat Markers (`XEP-0333`), Typing Indicators (`XEP-0085`), Presence & PEP/vCard Avatars (`XEP-0084`)
- Replies (`XEP-0461`), emoji reactions (`XEP-0444`), message edits (`XEP-0308`), retractions (`XEP-0424`), forwarding, and `XEP-0393` inline styling (`*bold*`, `_italic_`, `~strike~`, `` `code` ``)
- Encrypted media sharing via HTTP File Upload (`XEP-0363`) + OMEMO Media Sharing (`XEP-0454` `aesgcm://`), inline media/PDF/video/text previews, pre-send image editor (crop, draw, arrows, text, blur)
- Desktop notifications with inline reply, system tray badge, xdg-desktop-portal file dialogs, Ctrl+K quick switcher, Ctrl+F in-chat search, `/np`, `/image`, `/music`

## Building

Requires Go, SQLite, and Qt 6 development packages (`qt6-base`, `qt6-declarative`, `qt6-multimedia`).

```sh
make
./stanza --import-gajim   # optional: import existing Gajim history first
./stanza
```

## Data & Environment

- Data: `~/.local/share/stanza` (`messages.db`, `omemo.db`, `account.json`, optional `message.wav`)
- Cache: `~/.cache/stanza` (`media/`, `avatars/`, `links/`)
- Config: `~/.config/stanza`
- Env vars: `STANZA_JID`, `STANZA_PASSWORD`, `STANZA_OPEN=<jid>`, `STANZA_OFFLINE=1`, `STANZA_QML=<path>`

## License

MIT (see [LICENSE](LICENSE)).
