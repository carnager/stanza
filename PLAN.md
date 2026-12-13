# Stanza — Implementation Plan

A native Linux XMPP desktop client with OMEMO encryption: pure Go with [`mellium.im/xmpp`](https://mellium.im/) for XMPP, [`go.mau.fi/libsignal`](https://pkg.go.dev/go.mau.fi/libsignal) for OMEMO (`eu.siacs.conversations.axolotl`), and Qt 6 / QtQuick (via [`miqt`](https://github.com/mappu/miqt)) for the UI. No Electron, no web view, no external daemon.

Sibling project to [WhatsUp](/home/carnager/Code/WhatsUp) and [Signum](/home/carnager/Code/Signum), reusing Signum's native Qt 6 UI, protocol-neutral SQLite message store, and desktop integrations while replacing the protocol edge with XMPP + OMEMO and adding a one-way Gajim importer.

---

## 1. Core Decisions

| Area | Decision | Notes |
| --- | --- | --- |
| **Name / Binary** | `Stanza` / `stanza` | Desktop file `stanza.desktop`, icon `assets/stanza.svg`, target repo `/home/carnager/Code/Stanza` |
| **License** | **MIT** | `mellium.im/xmpp` (BSD-2-Clause) and `go.mau.fi/libsignal` (MPL-2.0) have no AGPL requirement |
| **Account Scope** | Single account in v1 | Matches existing Gajim usage (1 account, 6 contacts, ~20.8k 1:1 messages, 99.97% OMEMO); schema keeps room for multi-account if ever needed |
| **XMPP Stack** | `mellium.im/xmpp` | Pure Go, modular RFC 6120/6121 + XEPs, clean XML stream handling & reconnects |
| **OMEMO Stack** | Legacy OMEMO 0.3 (`eu.siacs.conversations.axolotl`) on `go.mau.fi/libsignal` | Exact wire protocol used by Gajim 2.8.0, Conversations, Dino, Monal; pure Go, no C/Rust FFI build step |
| **Credentials** | OS keyring via D-Bus Secret Service (`org.freedesktop.secrets`) | Already use `github.com/godbus/dbus/v5`; avoid plaintext passwords on disk (with optional env/config override for dev) |
| **Data / Cache** | `~/.local/share/stanza`, `~/.cache/stanza`, `~/.config/stanza` | Mirrors WhatsUp/Signum XDG layout (`omemo.db`, `messages.db`, `config.json`, `media/`, `avatars/`, `links/`) |
| **Env vars** | `STANZA_DEBUG`, `STANZA_OPEN`, `STANZA_OFFLINE`, `STANZA_QML` | Mirrors `SIGNUM_*` / `WHATSUP_*` dev helpers |

---

## 2. Reuse vs. Rewrite Map (from Signum & WhatsUp)

### Carry over largely unchanged (rebrand `signum` → `stanza`)
* `main.go` — app wiring, XDG paths, Qt initialization, CLI flags (`--import-gajim`, `--import-gajim-omemo`)
* `model.go` — Qt `ListModel` bridge
* `emoji.go`, `emoji/emoji.tsv` — emoji picker and `:name` completion
* `notify.go`, `sound.go`, `tray.go`, `portal.go` — desktop notifications (with inline reply), message sound, tray icon, xdg-desktop-portal file dialogs
* `editimage.go`, `imagegen.go`, `nowplaying.go`, `musicdiary.go`, `switcher.go`, `banner.go` — image editor, `/image`, `/np`, `/music`, Ctrl+K switcher, banners
* `preview.go` — inline media previews (images, video frames, PDFs, text snippets), reading `AttachmentMeta` from JSON `meta`
* `links.go` — privacy-preserving link previews (incoming links never phone home; outgoing links fetch locally or read imported Gajim OpenGraph previews)
* `qml/main.qml` — swap QR provisioning screen for a clean JID + password login view (+ optional "Import Gajim history" action), pick an XMPP accent palette (e.g. warm indigo/amber or teal distinct from WhatsApp green and Signal blue), add per-chat OMEMO lock badge & fingerprint inspection, remove Signal-only disappearing/view-once controls

### Adapt from Signum / WhatsUp
* **`store.go`** (from Signum):
  * Keep Signum's protocol-neutral JSON `meta` column (`AttachmentMeta`, `QuoteMeta`, `LinkPreviewMeta`, `EncryptionMeta`).
  * Replace Signal `CDN*` attachment fields with XMPP `URL` (`https://...` or `aesgcm://...`), `Encrypted` flag, `AESKey`/`IV` (or parsed `aesgcm` fragment), `Mime`, `FileName`, `Size`, `Width`, `Height`, `Hash`.
  * Track both XMPP `origin_id` / `msg_id` and server-assigned `stanza_id` (`XEP-0359`) for reliable MAM deduplication, edits (`XEP-0308`), reactions (`XEP-0444`), replies (`XEP-0461`), retractions (`XEP-0424`), and receipts (`XEP-0184`/`0333`).
  * Store `mam_state` (last synced server `stanza_id` & timestamp) and `roster` / `contacts` (bare JID, roster name, subscription state, avatar SHA-1, presence/status).
* **`markup.go`** (start from WhatsUp's inline parser):
  * XMPP Message Styling (`XEP-0393`) uses `*bold*`, `_italic_`, `~strikethrough~`, `` `code` ``, ```` ```pre``` ````, and `> quote` — almost identical to WhatsUp's inline markup.
* **`avatars.go`**:
  * Fetch and cache PEP User Avatars (`XEP-0084`, keyed by SHA-1 hash) with `vcard-temp` fallback.
* **`info.go` & `app.go`**:
  * Point `app` at `*XMPP` instead of `*Signal`.
  * Show contact JID, presence / resources, OMEMO device fingerprints + trust toggles (BTBV: Blind Trust Before Verification), shared media/files/links, and "New Chat" by JID (with roster add / presence subscription request).

### Write fresh
* **`xmpp.go`** — Core XMPP connection lifecycle via `mellium.im/xmpp`: DirectTLS / StartTLS, SASL (`SCRAM-SHA-256` / `SCRAM-SHA-1` / `PLAIN`), Stream Management (`XEP-0198`) resume & acks, Ping (`XEP-0199`) keepalive, Roster (`RFC 6121`), Presence, Carbons (`XEP-0280`), MAM (`XEP-0313`), HTTP File Upload (`XEP-0363`), PEP (`XEP-0060`/`0163`), and message/action XEPs.
* **`omemo.go` & `omemo_store.go`** — OMEMO 0.3 (`eu.siacs.conversations.axolotl`) protocol layer on top of `go.mau.fi/libsignal`:
  * SQLite persistence (`omemo.db`) for own device ID + identity keypair, signed prekey, 100 one-time prekeys, remote device lists, Double Ratchet sessions, and per-device trust state (`undecided` / `blind_trusted` / `verified` / `untrusted`).
  * PEP device-list publish/subscribe (`eu.siacs.conversations.axolotl.devicelist`) and bundle publish/fetch (`eu.siacs.conversations.axolotl.bundles:<rid>`).
  * Per-message encryption (encrypting for all trusted recipient devices + own other devices), decryption (handling `PreKeySignalMessage` and `SignalMessage`, replenishing consumed prekeys), and `aesgcm://` (`XEP-0454`) file encryption/decryption.
* **`gajim_import.go`** — Read-only importer for Gajim's [logs.db](/home/carnager/.local/share/gajim/logs.db), [downloads](/home/carnager/.local/share/gajim/downloads), and (opt-in) [omemo_rasi@xmpp.social.db](/home/carnager/.local/share/gajim/omemo_rasi@xmpp.social.db).

---

## 3. Protocol & Feature Mapping

| Concept | Signum (Signal) | Stanza (XMPP) |
| --- | --- | --- |
| **1:1 Chat ID** | `aci:<uuid>` | Bare JID (`alice@example.org`) |
| **Group Chat ID** | `group:<id>` | Room bare JID (`room@conference.example.org`) *(Phase 5)* |
| **Message ID** | `<sentTs>_<authorACI>` | Canonical local ID + indexed `origin_id`/`id` and MAM `stanza_id` |
| **Login** | QR code provisioning | JID + password (keyring-backed) |
| **History Sync** | One-shot linked-device transfer | MAM (`XEP-0313`) catch-up from watermark + Gajim `logs.db` import |
| **Multi-device Live Sync** | `SyncMessage.Sent` | Carbons (`XEP-0280`) + OMEMO self-device encryption |
| **Encryption** | Mandatory Signal Protocol | OMEMO 0.3 (`eu.siacs.conversations.axolotl`) default-on per chat, toggleable |
| **Media** | Signal CDN encrypted blobs | HTTP File Upload (`XEP-0363`) + OOB (`XEP-0066`) + `aesgcm://` (`XEP-0454`) |
| **Presence & Typing** | Typing only | Online/away/DND/offline presence + Chat States (`XEP-0085`) |
| **Edits / Replies / Reactions / Deletes** | Native Signal DataMessage | `XEP-0308` / `XEP-0461` / `XEP-0444` / `XEP-0424` |
| **Formatting** | UTF-16 `BodyRange` spans | `XEP-0393` inline styling (`*bold*`, `_italic_`, `~strike~`, `` `code` ``) |

---

## 4. Gajim Migration Strategy

### Safe Development Mode (Default)
1. **Import decrypted history (`stanza --import-gajim`):**
   * Opens `~/.local/share/gajim/logs.db` **read-only** (`?mode=ro&immutable=1` or snapshot copy if Gajim holds WAL).
   * Imports `contact` + `remote` names, `message` rows (including OMEMO-decrypted text, timestamps, directions), `message.correction_id` (folded into edited state), `reply`, `reaction`, `retraction`, `oob` + `filetransfer` metadata, `opengraph` previews, `receipt` / `displayed_marker`, and `mam_archive_state` watermarks.
   * Copies/links cached media from `~/.local/share/gajim/downloads/` into `~/.cache/stanza/media/` so historical images/files render immediately without re-downloading.
   * Idempotent: safe to re-run to pull in newer Gajim history during testing.
2. **Run as a separate OMEMO device:**
   * Stanza generates its own fresh OMEMO `device_id` and publishes its bundle alongside Gajim.
   * Both clients can run safely at the same time while testing, with zero risk of corrupting Gajim's Double Ratchet sessions.

### Final Cutover Mode (Opt-In, One-Way)
When you are ready to retire Gajim permanently:
1. Close Gajim completely (importer verifies Gajim isn't running / locks aren't held).
2. Run `stanza --import-gajim --import-gajim-omemo`:
   * Re-syncs latest `logs.db` messages and MAM watermarks.
   * Reads `~/.local/share/gajim/omemo_<jid>.db` (`secret`, `identities`, `prekeys`, `signed_prekeys`, `sessions`), decodes `omemo-dr`'s libsignal `storage.proto` blobs into `omemo.db`, and adopts Gajim's `device_id`, identity keypair, trust levels, prekeys, and active Double Ratchet sessions.
3. Result: seamless cutover with zero "new device" warnings for contacts, preserved fingerprint trust, and decryption of any unread messages queued while Gajim was offline.

---

## 5. Phased Implementation Plan

### Phase 0 — Repo Bootstrap & XMPP/OMEMO Spike
1. Rename/initialize repo at `/home/carnager/Code/Stanza` with `git init`, MIT `LICENSE`, `go.mod`, `Makefile`.
2. Verify `mellium.im/xmpp` + `go.mau.fi/libsignal` + `miqt` + `go-sqlite3` build cleanly together.
3. Write a small CLI spike (`cmd/spike` or test harness) that connects to `xmpp.social`, authenticates, fetches roster + PEP OMEMO device list, publishes a test device bundle, and encrypts/decrypts an OMEMO message round-trip with Gajim/Conversations.
   * *Exit criteria:* Real OMEMO message sent and received cleanly between the Go spike and Gajim without ratchet/tag errors.

### Phase 1 — App Shell, Branding & Store
1. Port reusable Go files, QML, assets, and unit tests from [Signum](/home/carnager/Code/Signum) (plus `markup.go` baseline from [WhatsUp](/home/carnager/Code/WhatsUp)), rebranding to `Stanza` / `stanza`, new SVG icon, and accent palette.
2. Adapt `store.go` for XMPP JIDs, `stanza_id`/`origin_id` indexing, `AttachmentMeta` (`https`/`aesgcm`), `mam_state`, and `contacts`/roster table.
3. Replace the QR login view in `qml/main.qml` with a JID + password login view backed by D-Bus Secret Service keyring.
4. Stub `xmpp.go` so the full Qt 6 app compiles, launches, and passes ported unit tests.

### Phase 2 — Gajim History Importer (`gajim_import.go`)
1. Implement read-only `logs.db` + `downloads/` importer with unit tests against synthetic Gajim-schema fixtures.
2. Verify importing your real 20.8k messages renders cleanly in the Stanza UI (chat list order, OOB media previews, edits, reactions, replies, retractions, search, Ctrl+K switcher) in `STANZA_OFFLINE=1` mode before even going live.

### Phase 3 — Core XMPP, Carbons, MAM & OMEMO (`xmpp.go`, `omemo.go`)
1. Implement connection manager: SRV/DirectTLS/StartTLS dial, SASL auth, `XEP-0198` Stream Management (resume + acks), `XEP-0199` pings, automatic backoff reconnect.
2. Roster sync, presence updates (online/away/DND/offline + subscription requests), and `XEP-0280` Message Carbons.
3. `XEP-0313` MAM catch-up on connect using stored watermarks (with `stanza-id` / `origin-id` deduplication).
4. Full OMEMO 0.3 (`eu.siacs.conversations.axolotl`):
   * Own device list & bundle management, automatic prekey replenishment.
   * BTBV trust model (trust new devices automatically until explicitly verified/revoked, matching Gajim/Conversations).
   * Sending/receiving encrypted 1:1 messages + encrypting to own other devices for Carbons/multi-device sync.
   * `XEP-0085` chat states (typing), `XEP-0184` delivery receipts, `XEP-0333` displayed/read markers.

### Phase 4 — Media, Avatars & Rich Actions
1. `XEP-0363` HTTP File Upload + `XEP-0454` `aesgcm://` encryption/decryption + `XEP-0066` OOB elements (with auto-download, image editor, thumbnails, PDF/video/text previews).
2. `XEP-0084` PEP User Avatars (with `vcard-temp` fallback) wired into `avatars.go`.
3. Rich message actions (both plaintext & OMEMO-wrapped where supported):
   * Message Corrections (`XEP-0308`)
   * Emoji Reactions (`XEP-0444`)
   * Message Replies (`XEP-0461` + `XEP-0428` fallback stripping)
   * Message Retraction (`XEP-0424`)
   * Forwarding & Info panel (`info.go` with OMEMO fingerprints, trust toggles, shared media/links).
4. Contact management: add contact by JID, accept/send presence subscription requests.

### Phase 5 — Gajim OMEMO Takeover & Optional MUC Support
1. Implement `--import-gajim-omemo` (`omemo-dr` `storage.proto` decoder → `omemo.db`), with strict safety checks (refuse if Gajim is running, backup existing DB, verify session round-trip with unit tests).
2. *(Optional / as needed)* MUC group chats (`XEP-0045`) + Bookmarks 2 (`XEP-0402`), including OMEMO in private non-anonymous rooms.

### Phase 6 — Testing, Hardening & Packaging
1. Unit tests for OMEMO 0.3 crypto/XML framing (including tag-in-key vs tag-in-payload edge cases), `gajim_import.go`, `markup.go` (`XEP-0393`), `store.go` (MAM dedup, corrections, retractions), and `aesgcm://` streaming crypto.
2. Live interoperability test pass against Gajim and Conversations (1:1 OMEMO, `aesgcm://` media, edits, reactions, replies, retractions, suspend/resume reconnect).
3. `README.md` and `packaging/arch/PKGBUILD` (`stanza-git`).

---

## 6. Key Risks & Gotchas

1. **OMEMO 0.3 GCM tag quirk:** In `eu.siacs.conversations.axolotl`, the 16-byte AES-128-GCM auth tag is appended to the 16-byte AES key inside each `<key>` element (32 bytes total), while `<payload>` contains only ciphertext. Handle both 32-byte key+tag (standard OMEMO 0.3) and 16-byte key with tag-on-payload (rare legacy clients) on decrypt, and always emit standard 32-byte key+tag on encrypt.
2. **Never share an active OMEMO device ID concurrently:** Running Gajim and Stanza simultaneously with the same `device_id` immediately desyncs Double Ratchet chains. Enforce separate device IDs during testing and gate `--import-gajim-omemo` behind an explicit flag + process check.
3. **MAM vs. Live Stanza Deduplication:** An outgoing message echoed via Carbons and later fetched via MAM can have a different outer `id` vs inner `origin-id` vs archive `stanza-id`. Index both `origin_id` and `stanza_id` in `store.go` so catch-up sync never creates duplicate bubbles.
4. **Encrypted Replies & Corrections in Legacy OMEMO 0.3:** Because legacy OMEMO 0.3 only encrypts `<body>` (unlike OMEMO 2 + SCE), `<replace>`, `<reply>`, `<reactions>`, and `<retract>` elements live alongside `<encrypted>` on the outer stanza (matching Gajim/Conversations behavior). Handle both encrypted body + outer metadata cleanly.
5. **PreKey Replenishment & Broken Sessions:** Always republish the PEP bundle after consuming one-time prekeys, and support empty OMEMO KeyTransportElement messages to heal broken sessions cleanly instead of silently dropping undecryptable stanzas.
