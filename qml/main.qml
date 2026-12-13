import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import QtQuick.Dialogs
import QtMultimedia

ApplicationWindow {
    id: root
    width: 1200
    height: 800
    minimumWidth: 760
    minimumHeight: 480
    visible: true
    title: totalUnread > 0 ? "Stanza (" + totalUnread + ")" : "Stanza"
    color: t.bg
    font.family: "Inter"
    font.pixelSize: 14

    // ---- state set from Go ----
    property string currentJid: ""
    property string currentName: ""
    property string currentSubtitle: ""
    property bool currentTyping: false
    property string currentAvatar: ""
    property string currentInitials: ""
    property string currentColor: "#888"
    property bool currentPinned: false
    property bool currentArchived: false
    property bool currentMuted: false
    property bool currentEncrypted: true
    property bool loginRequired: false
    property string loginJid: ""
    property string loginError: ""
    property bool gajimAvailable: false
    property bool muteAll: false
    property bool pageLayout: true      // messages as a page (else bubbles)
    property string switcherItems: "[]" // quick switcher results (JSON, from Go)
    // find in chat (Ctrl+F): hits newest first, each {id, depth}
    property bool findOpen: false
    property string findResults: "[]"
    readonly property var findHits: JSON.parse(findResults)
    property int findIdx: 0
    property string findId: ""          // the hit being shown, highlighted while the bar is open
    onFindResultsChanged: { findIdx = 0; Qt.callLater(findGo) }   // not inside the Go call that set it
    function openFind() { findOpen = true; findField.forceActiveFocus(); findField.selectAll(); if (findField.text !== "") call("find", findField.text) }
    function closeFind() { findOpen = false; findId = ""; findResults = "[]"; composer.forceActiveFocus() }
    function findStep(d) {   // d = +1 older, -1 newer
        if (findHits.length === 0) return
        findIdx = (findIdx + d + findHits.length) % findHits.length
        findGo()
    }
    function findGo() {
        var h = findHits[findIdx]
        if (!h) { findId = ""; return }
        if (h.depth > messageModel.rowCount()) call("reveal", "" + h.depth)
        Qt.callLater(function() { findId = h.id; jumpTo(h.id) })
    }
    property string messageSound: ""
    property int soundRequest: 0
    property string statusText: ""
    property string qrSource: ""
    property bool loggedIn: false
    property bool hasMore: false
    property bool showArchived: false
    property int totalUnread: 0
    property var emojiGroups: []
    property string pastedFiles: ""
    property string exactEmoji: ""
    property int raiseRequest: 0
    property string searchText: search.text
    property string chatFilter: ""
    readonly property bool isDark: t.dark
    property bool trayAvailable: false
    property bool portalOK: false
    property string pickedFiles: ""
    onPickedFilesChanged: if (pickedFiles !== "") addAttachments(pickedFiles.split("\n"))
    property string viewerReady: ""
    property string imageSkills: ""                  // JSON from Go for the /image dialog
    property string imageResult: ""                  // generated file url, or "!error"
    property string musicDiaryState: ""              // JSON config from Go for /music dialog
    property string musicDiaryPreview: ""            // JSON preview state from Go for /music dialog
    property string blurReady: ""                    // "url\nx,y,w,h\npatch url" from Go
    onBlurReadyChanged: {
        var f = blurReady.split("\n")
        if (f.length === 3 && f[2] !== "") { editor.patches[f[0] + "|" + f[1]] = f[2]; editor.rev++ }
    }
    property var gen: null                           // running generation {skill, skillName, provider, prompt, error}
    property double genStart: 0
    property int genSecs: 0
    Timer { interval: 1000; repeat: true; running: root.gen !== null && root.gen.error === ""; onTriggered: root.genSecs = Math.round((Date.now() - root.genStart) / 1000) }
    property string genStatus: ""                    // step reported by the CLI, if any
    function providerLabel(id) {
        return ({codex: "ChatGPT (Codex)", antigravity: "Gemini (Antigravity)", openai: "OpenAI API", google: "Gemini API"})[id] || id
    }
    function startGeneration(skill, skillName, provider, prompt) {
        genStatus = ""
        gen = {skill: skill, skillName: skillName, provider: provider, prompt: prompt, error: ""}
        genStart = Date.now(); genSecs = 0
        call("generateImage", skill, provider, prompt)
    }
    function cancelGeneration() { if (gen !== null && gen.error === "") call("cancelImage"); gen = null }
    onImageResultChanged: {
        if (imageResult === "" || gen === null) return
        if (imageResult.charAt(0) === "!") { gen = Object.assign({}, gen, {error: imageResult.substring(1)}); return }
        gen = null
        addAttachments([imageResult])
    }
    onAttachmentsChanged: {
        if (attachments.length === 0 && editor.opened) editor.close()
        draftTimer.restart()
    }
    // link preview for the message being typed
    property string composerLink: ""                 // JSON from Go
    readonly property var cLink: composerLink !== "" ? JSON.parse(composerLink) : null
    property string linkUrl: ""                      // first URL in the composer
    property string linkDismissed: ""                // user closed the preview for this URL
    readonly property bool showComposerLink: linkUrl !== "" && linkUrl !== linkDismissed && editId === ""
    readonly property bool linkLoading: cLink === null || cLink.url !== linkUrl
    readonly property bool linkHasData: !linkLoading && (cLink.title !== "" || cLink.image !== "")
    readonly property string linkHost: linkUrl.replace(/^https?:\/\/(www\.)?/i, "").split(/[\/?#]/)[0]
    Timer {
        id: linkTimer
        interval: 250
        onTriggered: {
            var m = composer.text.match(/https?:\/\/[^\s<>"]+[^\s<>".,;:!?)\]]/)
            var u = m ? m[0] : ""
            if (u === root.linkUrl) return
            root.linkUrl = u
            root.call("linkPreview", u)
        }
    }
    onViewerReadyChanged: if (viewerReady !== "") viewer.ready(viewerReady)
    function pickFiles() { if (portalOK) call("pickFiles"); else fileDialog.open() }
    property int trayToggle: 0
    onTrayToggleChanged: {
        if (root.visible && root.active) root.hide()
        else { root.show(); root.raise(); root.requestActivate() }
    }
    // with a tray icon, closing the window only hides it
    onClosing: (close) => { if (trayAvailable) { close.accepted = false; root.hide() } }
    property bool infoOpen: false
    property string infoName: ""
    property string infoSub: ""
    property string infoAbout: ""
    property string infoCreated: ""
    property string infoAvatar: ""
    property string infoInitials: ""
    property string infoColor: "#888"
    property string infoDetails: "[]"
    property int infoMediaTotal: 0
    property int infoFilesTotal: 0
    property int infoLinksTotal: 0
    property string infoTab: "media"
    // the chosen tab, or the first one that has something in it
    readonly property string infoTabShown:
        (infoTab === "media" && infoMediaTotal > 0) || (infoTab === "files" && infoFilesTotal > 0)
            || (infoTab === "links" && infoLinksTotal > 0) ? infoTab
        : infoMediaTotal > 0 ? "media" : infoFilesTotal > 0 ? "files" : "links"

    // ---- local UI state ----
    property string replyId: ""
    property string replyName: ""
    property string replyText: ""
    property string replyThumb: ""
    property bool replyVideo: false
    property string editId: ""
    property var attachments: []
    // unsent messages per chat: jid -> composer state (JSON); Go keeps them across restarts
    property string savedDrafts: "{}"
    property var drafts: ({})
    property string draftJid: ""        // the chat the composer's contents belong to
    onSavedDraftsChanged: drafts = JSON.parse(savedDrafts)
    property var attachFrames: ({})                  // video url -> still ("" if none)
    property string attachFrame: ""                  // "url\nstill" from Go
    onAttachFrameChanged: {
        var i = attachFrame.indexOf("\n")
        if (i < 0) return
        var m = Object.assign({}, attachFrames)
        m[attachFrame.substring(0, i)] = attachFrame.substring(i + 1)
        attachFrames = m
    }
    property string flashId: ""

    onRaiseRequestChanged: { root.show(); root.raise(); root.requestActivate(); composer.forceActiveFocus() }
    onCurrentJidChanged: {
        if (draftJid !== "") saveDraft(draftJid)
        cancelCompose(); attachments = []; composer.text = ""
        draftJid = currentJid
        loadDraft(currentJid)
        if (findOpen) { findOpen = false; findId = ""; findResults = "[]" }
        msgList.scrollToEnd()
        if (currentJid !== "" && !search.activeFocus) composer.forceActiveFocus()
        if (currentJid === "") infoOpen = false
        else if (infoOpen) call("info")
    }
    onInfoOpenChanged: if (infoOpen) call("info")
    property string numberResolved: ""
    onNumberResolvedChanged: if (numberResolved !== "") { search.text = ""; composer.forceActiveFocus() }
    onChatFilterChanged: call("search")
    onSearchTextChanged: call("search")
    onStatusTextChanged: if (statusText !== "") statusTimer.restart()
    Timer { id: statusTimer; interval: 8000; onTriggered: root.statusText = "" }
    onSoundRequestChanged: messageChime.play()
    SoundEffect { id: messageChime; source: root.messageSound }

    // ---- call into Go ----
    function call(cmd, a, b, c) {
        bridge.setData(bridge.index(0, 0), JSON.stringify({cmd: cmd, a: a || "", b: b || "", c: c || ""}))
    }

    // role ids of the Go models (Qt.UserRole + 1 + index)
    readonly property var msgRole: ({msgId: 257, fromMe: 258, plain: 260, time: 261, kind: 263, media: 264, deleted: 279,
                                     preview: 283, viewKind: 285})
    function clock(ms) { var s = Math.floor(ms / 1000); return Math.floor(s / 60) + ":" + ("0" + s % 60).slice(-2) }
    function msgData(i, r) { return messageModel.data(messageModel.index(i, 0), msgRole[r]) }
    function chatJidAt(i) { return chatModel.data(chatModel.index(i, 0), 257) }
    function chatKindAt(i) { return chatModel.data(chatModel.index(i, 0), 268) }

    // ================================================================ theme
    SystemPalette { id: sys; colorGroup: SystemPalette.Active }
    QtObject {
        id: t
        readonly property bool dark: sys.window.hslLightness < 0.5
        // cool neutrals, Stanza jade accent (darker in light mode to keep contrast)
        readonly property color bg:        dark ? "#131618" : "#f9fbfa"   // conversation backdrop
        readonly property color panel:     dark ? "#191d20" : "#f0f4f3"   // sidebar, header, composer
        readonly property color field:     dark ? "#22272b" : "#ffffff"   // inputs
        readonly property color raised:    dark ? "#22272b" : "#ffffff"   // incoming bubbles, popups
        readonly property color hover:     dark ? "#20262a" : "#e5ece9"
        readonly property color selected:  dark ? "#283136" : "#d8e5e0"
        readonly property color raisedHover: dark ? "#2c353b" : "#ebf1ef" // hover on popups/menus
        readonly property color line:      dark ? "#2a3236" : "#dae3df"
        readonly property color text:      dark ? "#eaeef0" : "#171d1b"
        readonly property color text2:     dark ? "#aeb8b6" : "#4a5652"
        readonly property color text3:     dark ? "#869290" : "#657470"
        readonly property color accent:    dark ? "#38c99e" : "#158062"
        readonly property color accentSoft: dark ? "#143028" : "#d8f5ea"
        readonly property color accentFg:  dark ? "#071f17" : "#ffffff"   // text and icons on accent
        readonly property color outBubble: dark ? "#16382e" : "#d6f5ea"
        readonly property color outText:   dark ? "#e9fff7" : "#0b2e22"
        readonly property color ownTint:   dark ? "#14201d" : "#ecfaf5"   // own runs, page layout
        readonly property color link:      dark ? "#68d8b6" : "#116b52"
        readonly property color read:      dark ? "#4fd8b0" : "#148c6b"
        readonly property color danger:    dark ? "#ff6b6b" : "#d93636"
        readonly property color dot:       dark ? "#0affffff" : "#0b000000"
    }
    // Controls (menus, dialogs, scrollbars, tooltips) take these colours
    palette.window: t.raised
    palette.windowText: t.text
    palette.base: t.field
    palette.text: t.text
    palette.button: t.field
    palette.buttonText: t.text
    palette.highlight: t.accent
    palette.highlightedText: t.accentFg
    palette.placeholderText: t.text3
    palette.mid: t.line
    palette.light: t.hover
    palette.dark: t.line
    palette.midlight: t.hover
    palette.toolTipBase: t.raised
    palette.toolTipText: t.text

    // ================================================================ icons (Lucide, ISC licence)
    readonly property var icons: ({
        search: '<circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/>',
        compose: '<path d="M12 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7"/><path d="M18.375 2.625a1 1 0 0 1 3 3l-9.013 9.014a2 2 0 0 1-.853.505l-2.873.84a.5.5 0 0 1-.62-.62l.84-2.873a2 2 0 0 1 .506-.852z"/>',
        more: '<circle cx="12" cy="12" r="1"/><circle cx="12" cy="5" r="1"/><circle cx="12" cy="19" r="1"/>',
        smile: '<circle cx="12" cy="12" r="10"/><path d="M8 14s1.5 2 4 2 4-2 4-2"/><line x1="9" x2="9.01" y1="9" y2="9"/><line x1="15" x2="15.01" y1="9" y2="9"/>',
        clip: '<path d="m21.44 11.05-9.19 9.19a6 6 0 0 1-8.49-8.49l8.57-8.57A4 4 0 1 1 18 8.84l-8.59 8.57a2 2 0 0 1-2.83-2.83l8.49-8.48"/>',
        send: '<path d="M3.714 3.048a.498.498 0 0 0-.683.627l2.843 7.627a2 2 0 0 1 0 1.396l-2.842 7.627a.498.498 0 0 0 .682.627l18-8.5a.5.5 0 0 0 0-.904z"/><path d="M6 12h16"/>',
        x: '<path d="M18 6 6 18"/><path d="m6 6 12 12"/>',
        blank: '',
        pin: '<path d="M12 17v5"/><path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z"/>',
        mute: '<path d="M8.7 3A6 6 0 0 1 18 8a21.3 21.3 0 0 0 .6 5"/><path d="M17 17H3s3-2 3-9a4.67 4.67 0 0 1 .3-1.7"/><path d="M10.3 21a1.94 1.94 0 0 0 3.4 0"/><path d="m2 2 20 20"/>',
        bell: '<path d="M10.268 21a2 2 0 0 0 3.464 0"/><path d="M3.262 15.326A1 1 0 0 0 4 17h16a1 1 0 0 0 .74-1.673C19.41 13.956 18 12.499 18 8A6 6 0 0 0 6 8c0 4.499-1.411 5.956-2.738 7.326"/>',
        archive: '<rect width="20" height="5" x="2" y="3" rx="1"/><path d="M4 8v11a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8"/><path d="M10 12h4"/>',
        back: '<path d="m12 19-7-7 7-7"/><path d="M19 12H5"/>',
        check: '<path d="M20 6 9 17l-5-5"/>',
        checks: '<path d="M18 6 7 17l-5-5"/><path d="m22 10-7.5 7.5L13 16"/>',
        play: '<polygon points="6 3 20 12 6 21 6 3" fill="currentColor"/>',
        pause: '<rect x="14" y="4" width="4" height="16" rx="1" fill="currentColor"/><rect x="6" y="4" width="4" height="16" rx="1" fill="currentColor"/>',
        reply: '<polyline points="9 17 4 12 9 7"/><path d="M20 18v-2a4 4 0 0 0-4-4H4"/>',
        copy: '<rect width="14" height="14" x="8" y="8" rx="2" ry="2"/><path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"/>',
        trash: '<path d="M3 6h18"/><path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6"/><path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2"/>',
        download: '<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="7 10 12 15 17 10"/><line x1="12" x2="12" y1="15" y2="3"/>',
        open: '<path d="M15 3h6v6"/><path d="M10 14 21 3"/><path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/>',
        down: '<path d="m6 9 6 6 6-6"/>',
        up: '<path d="m18 15-6-6-6 6"/>',
        file: '<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M10 9H8"/><path d="M16 13H8"/><path d="M16 17H8"/>',
        edit: '<path d="M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z"/>',
        chat: '<path d="M7.9 20A9 9 0 1 0 4 16.1L2 22Z"/>',
        mic: '<path d="M12 2a3 3 0 0 0-3 3v7a3 3 0 0 0 6 0V5a3 3 0 0 0-3-3Z"/><path d="M19 10v2a7 7 0 0 1-14 0v-2"/><line x1="12" x2="12" y1="19" y2="22"/>',
        read: '<path d="M18 6 7 17l-5-5"/><path d="m22 10-7.5 7.5L13 16"/>',
        forward: '<polyline points="15 17 20 12 15 7"/><path d="M4 18v-2a4 4 0 0 1 4-4h12"/>',
        info: '<circle cx="12" cy="12" r="10"/><path d="M12 16v-4"/><path d="M12 8h.01"/>',
        users: '<path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.87"/><path d="M16 3.13a4 4 0 0 1 0 7.75"/>',
        image: '<rect width="18" height="18" x="3" y="3" rx="2" ry="2"/><circle cx="9" cy="9" r="2"/><path d="m21 15-3.086-3.086a2 2 0 0 0-2.828 0L6 21"/>',
        video: '<path d="m16 13 5.223 3.482a.5.5 0 0 0 .777-.416V7.87a.5.5 0 0 0-.752-.432L16 10.5"/><rect x="2" y="6" width="14" height="12" rx="2"/>',
        music: '<path d="M9 18V5l12-2v13"/><circle cx="6" cy="18" r="3"/><circle cx="18" cy="16" r="3"/>',
        filetext: '<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M10 9H8"/><path d="M16 13H8"/><path d="M16 17H8"/>',
        archivefile: '<rect width="20" height="5" x="2" y="3" rx="1"/><path d="M4 8v11a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8"/><path d="M10 12h4"/>',
        left: '<path d="m15 18-6-6 6-6"/>',
        right: '<path d="m9 18 6-6-6-6"/>',
        zoomin: '<circle cx="11" cy="11" r="8"/><line x1="21" x2="16.65" y1="21" y2="16.65"/><line x1="11" x2="11" y1="8" y2="14"/><line x1="8" x2="14" y1="11" y2="11"/>',
        zoomout: '<circle cx="11" cy="11" r="8"/><line x1="21" x2="16.65" y1="21" y2="16.65"/><line x1="8" x2="14" y1="11" y2="11"/>',
        volume: '<path d="M11 4.702a.705.705 0 0 0-1.203-.498L6.413 7.587A1.4 1.4 0 0 1 5.416 8H3a1 1 0 0 0-1 1v6a1 1 0 0 0 1 1h2.416a1.4 1.4 0 0 1 .997.413l3.383 3.384A.705.705 0 0 0 11 19.298z"/><path d="M16 9a5 5 0 0 1 0 6"/><path d="M19.364 18.364a9 9 0 0 0 0-12.728"/>',
        volumeoff: '<path d="M11 4.702a.705.705 0 0 0-1.203-.498L6.413 7.587A1.4 1.4 0 0 1 5.416 8H3a1 1 0 0 0-1 1v6a1 1 0 0 0 1 1h2.416a1.4 1.4 0 0 1 .997.413l3.383 3.384A.705.705 0 0 0 11 19.298z"/><line x1="22" x2="16" y1="9" y2="15"/><line x1="16" x2="22" y1="9" y2="15"/>',
        crop: '<path d="M6 2v14a2 2 0 0 0 2 2h14"/><path d="M18 22V8a2 2 0 0 0-2-2H2"/>',
        pencil: '<path d="M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z"/><path d="m15 5 4 4"/>',
        arrow: '<path d="M13 5H19V11"/><path d="M19 5L5 19"/>',
        text: '<polyline points="4 7 4 4 20 4 20 7"/><line x1="9" x2="15" y1="20" y2="20"/><line x1="12" x2="12" y1="4" y2="20"/>',
        blur: '<path d="M10.733 5.076a10.744 10.744 0 0 1 11.205 6.575 1 1 0 0 1 0 .696 10.747 10.747 0 0 1-1.444 2.49"/><path d="M14.084 14.158a3 3 0 0 1-4.242-4.242"/><path d="M17.479 17.499a10.75 10.75 0 0 1-15.417-5.151 1 1 0 0 1 0-.696 10.75 10.75 0 0 1 4.446-5.143"/><path d="m2 2 20 20"/>',
        undo: '<path d="M9 14 4 9l5-5"/><path d="M4 9h10.5a5.5 5.5 0 0 1 5.5 5.5a5.5 5.5 0 0 1-5.5 5.5H11"/>',
        redo: '<path d="m15 14 5-5-5-5"/><path d="M20 9H9.5A5.5 5.5 0 0 0 4 14.5A5.5 5.5 0 0 0 9.5 20H13"/>',
        plus: '<path d="M5 12h14"/><path d="M12 5v14"/>',
        reset: '<path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5"/>',
        sparkles: '<path d="M9.937 15.5A2 2 0 0 0 8.5 14.063l-6.135-1.582a.5.5 0 0 1 0-.962L8.5 9.936A2 2 0 0 0 9.937 8.5l1.582-6.135a.5.5 0 0 1 .963 0L14.063 8.5A2 2 0 0 0 15.5 9.937l6.135 1.581a.5.5 0 0 1 0 .964L15.5 14.063a2 2 0 0 0-1.437 1.437l-1.582 6.135a.5.5 0 0 1-.963 0z"/>',
        appwindow: '<rect x="2" y="4" width="20" height="16" rx="2"/><path d="M10 4v4"/><path d="M2 8h20"/><path d="M6 4v4"/>',
        timer: '<circle cx="12" cy="13" r="8"/><path d="M12 9v4l2 2"/><path d="M9 2h6"/><path d="M12 2v3"/>',
        eye: '<path d="M2.062 12.348a1 1 0 0 1 0-.696 10.75 10.75 0 0 1 19.876 0 1 1 0 0 1 0 .696 10.75 10.75 0 0 1-19.876 0"/><circle cx="12" cy="12" r="3"/>',
        lock: '<rect width="18" height="11" x="3" y="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/>',
        unlock: '<rect width="18" height="11" x="3" y="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0 1 9.9-1"/>'
    })
    // icon for an attachment, from its file name
    function fileIcon(name) {
        var e = name.toLowerCase().split(".").pop()
        if (["jpg","jpeg","png","gif","webp","bmp","svg","heic","avif"].indexOf(e) >= 0) return "image"
        if (["mp4","mkv","webm","mov","avi","m4v","3gp"].indexOf(e) >= 0) return "video"
        if (["mp3","ogg","opus","m4a","flac","wav","aac"].indexOf(e) >= 0) return "music"
        if (["zip","tar","gz","xz","7z","rar","zst","bz2"].indexOf(e) >= 0) return "archivefile"
        return "filetext"
    }
    function iconUrl(name, color) {
        var c = color.toString()
        var svg = '<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="' + c +
                  '" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" color="' + c + '">' +
                  (icons[name] || "").replace(/currentColor/g, c) + '</svg>'
        return "data:image/svg+xml;utf8," + encodeURIComponent(svg)
    }

    component Icon: Image {
        property string name: ""
        property color tint: t.text2
        property int size: 20
        width: size
        height: size
        sourceSize.width: size * 2
        sourceSize.height: size * 2
        source: root.iconUrl(name, tint)
        smooth: true
    }

    // Mouse-wheel scrolling: a fixed distance per notch with a short ease
    // (Qt's default flick-based wheel scrolling is sluggish). Touchpads with
    // pixel deltas scroll 1:1.
    component WheelScroll: WheelHandler {
        id: ws
        required property Flickable flick
        property real step: 200          // px per wheel notch
        property real dest: 0
        signal scrolled()                // after a scroll settled
        signal started()
        acceptedDevices: PointerDevice.Mouse | PointerDevice.TouchPad
        function clamp(y) {
            var lo = flick.originY - flick.topMargin
            var hi = flick.originY + flick.contentHeight + flick.bottomMargin - flick.height
            return Math.max(lo, Math.min(Math.max(lo, hi), y))
        }
        // Wayland attaches a small pixelDelta to mouse-wheel notches too; only
        // touchpads (which report a scroll phase) get 1:1 pixel scrolling
        onWheel: (ev) => scrollBy(ev.angleDelta.y, ev.phase !== Qt.NoScrollPhase || ev.angleDelta.y === 0 ? ev.pixelDelta.y : 0)
        function scrollBy(angle, pixels) {
            if (!anim.running) { dest = flick.contentY; started() }
            if (pixels !== 0) {
                anim.stop()
                flick.contentY = clamp(flick.contentY - pixels)
                dest = flick.contentY
                settle.restart()
                return
            }
            dest = clamp(dest - angle / 120 * step)
            anim.to = dest
            anim.restart()
        }
        property NumberAnimation anim: NumberAnimation {
            target: ws.flick; property: "contentY"
            duration: 160; easing.type: Easing.OutCubic
            onFinished: ws.done()
        }
        property Timer settle: Timer { interval: 120; onTriggered: ws.done() }
        // the content size may be re-estimated while scrolling: snap back inside
        function done() {
            var y = clamp(flick.contentY)
            if (Math.abs(y - flick.contentY) > 0.5) flick.contentY = y
            scrolled()
        }
    }

    component IconButton: AbstractButton {
        id: ib
        property string iconName: ""
        property int size: 38
        property int iconSize: 20
        property string tip: ""
        property color tint: t.text2
        implicitWidth: size
        implicitHeight: size
        hoverEnabled: true
        focusPolicy: Qt.NoFocus
        ToolTip.visible: tip !== "" && hovered
        ToolTip.text: tip
        ToolTip.delay: 600
        background: Rectangle { radius: ib.size / 2; color: ib.down ? t.selected : (ib.hovered ? t.hover : "transparent") }
        contentItem: Item {
            Icon { anchors.centerIn: parent; name: ib.iconName; size: ib.iconSize; tint: ib.hovered ? t.text : ib.tint }
        }
    }

    component Avatar: Item {
        id: avatar
        property string source: ""
        property string initials: ""
        property color tint: "#888"
        property string icon: ""
        Rectangle {
            anchors.fill: parent
            radius: width / 2
            color: avatar.tint
            visible: img.status !== Image.Ready
            Text {
                visible: avatar.icon === ""
                anchors.centerIn: parent
                text: avatar.initials
                color: "white"
                font.pixelSize: parent.height * 0.36
                font.weight: Font.DemiBold
            }
            Icon {
                visible: avatar.icon !== ""
                anchors.centerIn: parent
                name: avatar.icon
                size: parent.height * 0.46
                tint: t.accent
            }
        }
        Image {
            id: img
            anchors.fill: parent
            source: avatar.source
            sourceSize.width: width * 2
            sourceSize.height: height * 2
            smooth: true
            mipmap: true
            asynchronous: true
            cache: false
        }
    }

    component Chip: AbstractButton {
        id: chip
        property bool active: false
        implicitHeight: 30
        implicitWidth: label.implicitWidth + 26
        hoverEnabled: true
        focusPolicy: Qt.NoFocus
        background: Rectangle {
            radius: 15
            color: chip.active ? t.accentSoft : (chip.hovered ? t.hover : t.field)
        }
        contentItem: Text {
            id: label
            text: chip.text
            color: chip.active ? t.accent : t.text2
            font.pixelSize: 13
            font.weight: Font.Medium
            horizontalAlignment: Text.AlignHCenter
            verticalAlignment: Text.AlignVCenter
        }
    }

    component MenuEntry: MenuItem {
        id: me
        property string iconName: ""
        property bool destructive: false
        implicitHeight: visible ? 38 : 0
        implicitWidth: 220
        contentItem: Row {
            spacing: 12
            leftPadding: 4
            Icon {
                anchors.verticalCenter: parent.verticalCenter
                name: me.iconName; size: 17; visible: me.iconName !== ""
                tint: me.destructive ? t.danger : t.text2
            }
            Text {
                anchors.verticalCenter: parent.verticalCenter
                text: me.text
                color: me.destructive ? t.danger : (me.enabled ? t.text : t.text3)
                font.pixelSize: 14
            }
        }
        background: Rectangle { radius: 8; color: me.highlighted ? t.raisedHover : "transparent"; anchors.fill: parent; anchors.margins: 2 }
    }

    // the app's mark: a page of text on the accent
    component AppMark: Rectangle {
        id: mark
        property real size: 26
        width: size; height: size
        radius: size * 0.3
        color: t.accent
        Repeater {
            model: [0.46, 0.32, 0.18]
            Rectangle {
                required property real modelData
                required property int index
                x: mark.size * 0.27; y: mark.size * (0.33 + index * 0.155)
                width: mark.size * modelData; height: Math.max(2, mark.size * 0.085)
                radius: height / 2
                color: t.accentFg
            }
        }
    }

    component ThemedMenu: Menu {
        padding: 6
        background: Rectangle {
            implicitWidth: 230
            radius: 12
            color: t.raised
            border.width: 1
            border.color: t.line
        }
        delegate: MenuEntry {}
    }

    Shortcut {
        sequence: "Ctrl+K"
        enabled: root.loggedIn && !editor.opened && !viewer.opened
        onActivated: switcher.opened ? switcher.close() : switcher.open()
    }
    Shortcut {
        sequences: [StandardKey.Find]
        enabled: root.currentJid !== "" && !editor.opened && !viewer.opened && !switcher.opened
        onActivated: root.openFind()
    }
    Shortcut { sequence: "Ctrl+Q"; onActivated: { if (draftJid !== "") saveDraft(draftJid); Qt.quit() } }
    Shortcut { sequence: "Alt+Down"; onActivated: chatList.step(1) }
    Shortcut { sequence: "Alt+Up"; onActivated: chatList.step(-1) }
    Shortcut { sequence: "Alt+Shift+Down"; onActivated: chatList.stepUnread(1) }
    Shortcut { sequence: "Alt+Shift+Up"; onActivated: chatList.stepUnread(-1) }
    Shortcut { sequence: "Ctrl+E"; onActivated: emojiPicker.toggle(false, "") }
    Shortcut {
        sequences: [StandardKey.Paste]
        enabled: root.currentJid !== "" && !editor.opened && !viewer.opened && !switcher.opened && !imageDialog.opened && !forwardPicker.opened && !emojiPicker.visible
                 && !composer.activeFocus && !search.activeFocus && !findField.activeFocus
        onActivated: root.pasteAttachments()
    }

    // ================================================================ helpers
    // ---- drafts
    function draftData() {
        if (editId !== "") return null   // editing a sent message is not a draft
        var files = attachments.slice()
        if (composer.text.trim() === "" && replyId === "" && files.length === 0) return ""
        return JSON.stringify({text: composer.text, files: files,
                               reply: replyId === "" ? null : {id: replyId, name: replyName, text: replyText, thumb: replyThumb, video: replyVideo}})
    }
    function saveDraft(jid) {
        var data = draftData()
        if (data === null || (drafts[jid] || "") === data) return
        var d = Object.assign({}, drafts)
        if (data === "") delete d[jid]; else d[jid] = data
        drafts = d
        var line = composer.text.trim().split("\n")[0]
        if (line === "" && attachments.length > 0) line = "📎 " + (attachments.length === 1 ? fileName(attachments[0]) : attachments.length + " files")
        call("draft", jid, line, data)
    }
    function loadDraft(jid) {
        var raw = drafts[jid]
        if (!raw) return
        var d = JSON.parse(raw)
        composer.text = d.text || ""
        composer.cursorPosition = composer.text.length
        if (d.reply) { replyId = d.reply.id; replyName = d.reply.name; replyText = d.reply.text; replyThumb = d.reply.thumb; replyVideo = d.reply.video }
        if (d.files && d.files.length > 0) attachments = d.files
    }
    // saves shortly after typing stops, so a crash loses little
    Timer { id: draftTimer; interval: 700; onTriggered: if (root.draftJid !== "" && root.draftJid === root.currentJid) root.saveDraft(root.draftJid) }
    onReplyIdChanged: draftTimer.restart()

    function cancelCompose() {
        if (editId !== "") composer.text = ""
        linkUrl = ""; linkDismissed = ""; composerLink = ""
        replyId = ""; replyName = ""; replyText = ""; replyThumb = ""; replyVideo = false; editId = ""
    }
    function replyTo(m) {
        editId = ""
        replyId = m.msgId; replyName = m.who
        replyText = m.plain !== "" ? m.plain
                  : m.kind === "image" ? "📷 Photo" : m.kind === "video" ? "🎬 Video" : m.kind
        replyThumb = m.visualMedia ? m.media : ""
        replyVideo = m.kind === "video"
        composer.forceActiveFocus()
    }
    function startEdit(id, text) {
        replyId = ""; replyThumb = ""; replyVideo = false
        editId = id
        composer.text = text
        composer.cursorPosition = text.length
        composer.forceActiveFocus()
    }
    function editLastOwn() {
        for (var i = 0; i < messageModel.rowCount(); i++) {
            if (msgData(i, "fromMe") && msgData(i, "kind") === "" && !msgData(i, "deleted")) {
                startEdit(msgData(i, "msgId"), msgData(i, "plain"))
                return true
            }
        }
        return false
    }
    function jumpTo(id) {
        for (var i = 0; i < messageModel.rowCount(); i++) {
            if (msgData(i, "msgId") === id) {
                msgList.follow = false
                msgList.positionViewAtIndex(i, ListView.Center)
                flashId = ""; flashId = id
                return
            }
        }
        statusText = "Quoted message is not loaded"
    }
    function pasteAttachments() {
        if (currentJid === "" || editId !== "") return false
        call("paste")
        if (pastedFiles === "") return false
        addAttachments(pastedFiles.split("\n"))
        return true
    }
    function addAttachments(urls) {
        if (!urls || urls.length === 0) return
        var list = attachments.slice()
        for (var i = 0; i < urls.length; i++) {
            var u = urls[i].toString()
            if (u === "") continue
            list.push(u)
            if (fileIcon(u) === "video" && attachFrames[u] === undefined) call("attachFrame", u)
        }
        if (list.length === attachments.length) return
        var first = -1
        for (var j = attachments.length; j < list.length; j++)
            if (first < 0 && fileIcon(list[j]) === "image") first = j
        var start = attachments.length
        attachments = list
        if (editor.opened) editor.select(start)
        else if (first >= 0) editor.openAt(first)
        else composer.forceActiveFocus()
    }
    // name colours are pastel; on light backgrounds they need more weight to read
    function nameInk(c) { return t.dark ? c : Qt.darker(c, 1.65) }
    function fileName(u) { var s = decodeURIComponent(u.toString()); return s.substring(s.lastIndexOf("/") + 1) }
    function insertEmoji(e) {
        var pos = composer.cursorPosition
        composer.insert(pos, e)
        composer.cursorPosition = pos + e.length
        call("emojiUse", e)
    }
    function send() {
        var text = composer.text.trim()
        if (editId !== "") {
            if (text !== "") call("edit", editId, text)
            composer.text = ""
            cancelCompose()
            return
        }
        var img = text.match(/^\/image(?:\s+([\s\S]*))?$/i)
        if (img && attachments.length === 0) {
            imageDialog.openWith(img[1] || "")
            composer.text = ""
            return
        }
        var md = text.match(/^\/(?:music|musicdiary|md)(?:\s+([\s\S]*))?$/i)
        if (md && attachments.length === 0) {
            musicDialog.openWith(md[1] || "")
            composer.text = ""
            return
        }
        if (attachments.length > 0) {
            // the caption goes on the first file that can carry one (audio can't)
            var c = 0
            while (c < attachments.length - 1 && fileIcon(attachments[c]) === "music") c++
            for (var i = 0; i < attachments.length; i++)
                call("sendFile", attachments[i], i === c ? text : "", i === 0 ? replyId : "")
            attachments = []
        } else if (text !== "") {
            call("send", text, replyId, linkUrl !== "" && linkUrl === linkDismissed ? "nopreview" : "")
        } else return
        composer.text = ""
        cancelCompose()
        msgList.scrollToEnd()
    }

    // ================================================================ layout
    RowLayout {
        anchors.fill: parent
        spacing: 0

        // ------------------------------------------------ sidebar
        Rectangle {
            Layout.fillHeight: true
            Layout.preferredWidth: 360
            color: t.panel

            ColumnLayout {
                anchors.fill: parent
                spacing: 0

                // title row
                RowLayout {
                    Layout.fillWidth: true
                    Layout.preferredHeight: 64
                    Layout.leftMargin: 20
                    Layout.rightMargin: 10
                    spacing: 2
                    AppMark { size: 26; visible: !root.showArchived; Layout.rightMargin: 8 }
                    Text {
                        Layout.fillWidth: true
                        text: root.showArchived ? "Archived" : "stanza"
                        color: t.text
                        font.pixelSize: root.showArchived ? 22 : 20
                        font.weight: Font.Bold
                        font.letterSpacing: root.showArchived ? -0.3 : -0.6
                    }
                    IconButton {
                        iconName: root.muteAll ? "mute" : "bell"
                        tint: root.muteAll ? t.accent : t.text2
                        tip: root.muteAll ? "All chats muted — click to unmute" : "Mute all chats"
                        onClicked: root.call("muteAll", root.muteAll ? "0" : "1")
                    }
                    IconButton {
                        iconName: "compose"
                        tip: "New chat — search a contact or type a JID"
                        onClicked: { search.forceActiveFocus(); search.selectAll() }
                    }
                    IconButton {
                        id: appMenuBtn
                        iconName: "more"
                        tip: "Menu"
                        onClicked: appMenu.popup(appMenuBtn, 0, appMenuBtn.height + 4)
                    }
                    ThemedMenu {
                        id: appMenu
                        MenuEntry {
                            text: "Page layout"; iconName: root.pageLayout ? "check" : "blank"
                            onTriggered: root.call("layout", "page")
                        }
                        MenuEntry {
                            text: "Bubble layout"; iconName: root.pageLayout ? "blank" : "check"
                            onTriggered: root.call("layout", "bubbles")
                        }
                        MenuEntry {
                            text: "Import Gajim history"; iconName: "download"
                            visible: root.gajimAvailable
                            onTriggered: root.call("importGajim")
                        }
                        MenuEntry {
                            text: "Sign out"; iconName: "x"
                            visible: root.loggedIn
                            onTriggered: root.call("logout")
                        }
                    }
                }

                // search
                Rectangle {
                    Layout.fillWidth: true
                    Layout.leftMargin: 14
                    Layout.rightMargin: 14
                    Layout.preferredHeight: 40
                    radius: 20
                    color: t.field
                    border.width: search.activeFocus ? 1.5 : 0
                    border.color: t.accent
                    Icon {
                        id: searchIcon
                        anchors.left: parent.left
                        anchors.leftMargin: 14
                        anchors.verticalCenter: parent.verticalCenter
                        name: "search"; size: 17
                        tint: search.activeFocus ? t.accent : t.text3
                    }
                    TextField {
                        id: search
                        anchors.left: searchIcon.right
                        anchors.right: clearSearch.left
                        anchors.verticalCenter: parent.verticalCenter
                        leftPadding: 10
                        placeholderText: "Search or start a new chat"
                        placeholderTextColor: t.text3
                        color: t.text
                        font.pixelSize: 14
                        background: null
                        // refreshing happens in root.onSearchTextChanged, once the binding has updated
                        Keys.onEscapePressed: { text = ""; composer.forceActiveFocus() }
                        Keys.onDownPressed: chatList.forceActiveFocus()
                        onAccepted: if (chatList.count > 0) { chatList.activate(0); composer.forceActiveFocus() }
                    }
                    IconButton {
                        id: clearSearch
                        anchors.right: parent.right
                        anchors.rightMargin: 4
                        anchors.verticalCenter: parent.verticalCenter
                        visible: search.text !== ""
                        width: visible ? 32 : 0
                        size: 32; iconSize: 15; iconName: "x"
                        onClicked: search.text = ""
                    }
                }

                // filter chips
                Row {
                    Layout.fillWidth: true
                    Layout.leftMargin: 14
                    Layout.topMargin: 10
                    Layout.bottomMargin: 6
                    spacing: 6
                    visible: search.text === "" && !root.showArchived
                    Chip { text: "All"; active: root.chatFilter === ""; onClicked: root.chatFilter = "" }
                    Chip { text: "Unread"; active: root.chatFilter === "unread"; onClicked: root.chatFilter = "unread" }
                    Chip { text: "Groups"; active: root.chatFilter === "groups"; onClicked: root.chatFilter = "groups" }
                }

                ListView {
                    id: chatList
                    WheelScroll { flick: chatList }
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    Layout.topMargin: 4
                    clip: true
                    model: chatModel
                    boundsBehavior: Flickable.StopAtBounds
                    ScrollBar.vertical: ScrollBar { policy: ScrollBar.AsNeeded }
                    keyNavigationEnabled: false

                    function activate(i) {
                        var kind = chatKindAt(i), jid = chatJidAt(i)
                        if (kind === "archive" || kind === "back") root.call("toggleArchived")
                        else if (kind === "number") root.call("newChat", jid)
                        else { root.call("open", jid); if (search.text !== "") search.text = "" }
                    }
                    // next chat with unread messages in list order, wrapping around
                    function stepUnread(d) {
                        var cur = -1
                        for (var i = 0; i < count; i++)
                            if (chatJidAt(i) === root.currentJid) { cur = i; break }
                        for (var k = 1; k <= count; k++) {
                            var n = ((cur < 0 && d < 0 ? count : cur) + d * k + count * 2) % count
                            if (chatKindAt(n) === "chat" && chatModel.data(chatModel.index(n, 0), 261) > 0) {
                                root.call("open", chatJidAt(n))
                                positionViewAtIndex(n, ListView.Contain)
                                return
                            }
                        }
                        root.statusText = "No unread chats"
                    }
                    function step(d) {
                        var cur = -1
                        for (var i = 0; i < count; i++)
                            if (chatJidAt(i) === root.currentJid) { cur = i; break }
                        var n = cur + d
                        while (n >= 0 && n < count && chatKindAt(n) !== "chat") n += d
                        if (n < 0 || n >= count) return
                        root.call("open", chatJidAt(n))
                        positionViewAtIndex(n, ListView.Contain)
                    }
                    Keys.onDownPressed: step(1)
                    Keys.onUpPressed: step(-1)
                    Keys.onReturnPressed: composer.forceActiveFocus()

                    property real savedY: 0
                    Connections {
                        target: chatModel
                        function onModelAboutToBeReset() { chatList.savedY = chatList.contentY }
                        function onModelReset() { chatList.contentY = chatList.savedY }
                    }

                    Text {
                        anchors.centerIn: parent
                        visible: chatList.count === 0
                        text: search.text !== "" ? "No chats or contacts found" : (root.chatFilter === "unread" ? "No unread chats" : "No chats yet")
                        color: t.text3
                        font.pixelSize: 14
                    }

                    delegate: Item {
                        id: row
                        required property int index
                        required property string jid
                        required property string name
                        required property string preview
                        required property string time
                        required property int unread
                        required property string avatar
                        required property string initials
                        required property string tint
                        required property bool pinned
                        required property bool muted
                        required property bool archived
                        required property string rowKind
                        required property bool typing
                        required property bool draft
                        width: ListView.view.width
                        height: rowKind === "back" ? 46 : 60
                        readonly property bool current: rowKind === "chat" && jid === root.currentJid
                        readonly property bool special: rowKind === "archive" || rowKind === "number"

                        Rectangle {
                            anchors.fill: parent
                            anchors.leftMargin: 8
                            anchors.rightMargin: 8
                            anchors.topMargin: 1
                            anchors.bottomMargin: 1
                            radius: 10
                            color: row.current ? t.selected : (ma.containsMouse ? t.hover : "transparent")
                            Rectangle {
                                visible: row.current
                                width: 3; height: 24; radius: 1.5
                                anchors.verticalCenter: parent.verticalCenter
                                color: t.accent
                            }
                        }

                        // "← Archived" back row
                        Row {
                            visible: row.rowKind === "back"
                            anchors.verticalCenter: parent.verticalCenter
                            x: 22
                            spacing: 14
                            Icon { name: "back"; size: 18; tint: t.text2; anchors.verticalCenter: parent.verticalCenter }
                            Text { text: "Back to chats"; color: t.text2; font.pixelSize: 14; font.weight: Font.Medium; anchors.verticalCenter: parent.verticalCenter }
                        }

                        Avatar {
                            id: av
                            visible: row.rowKind !== "back"
                            width: 40; height: 40
                            anchors.left: parent.left
                            anchors.leftMargin: 18
                            anchors.verticalCenter: parent.verticalCenter
                            source: row.avatar
                            initials: row.initials
                            tint: row.special ? t.accentSoft : row.tint
                            icon: row.rowKind === "archive" ? "archive" : (row.rowKind === "number" ? "chat" : "")
                        }
                        Text {
                            id: nameText
                            visible: row.rowKind !== "back"
                            anchors.left: av.right
                            anchors.leftMargin: 12
                            anchors.right: timeText.left
                            anchors.rightMargin: 8
                            y: 11
                            text: row.name
                            elide: Text.ElideRight
                            color: t.text
                            font.pixelSize: 14
                            font.weight: row.unread > 0 ? Font.Bold : Font.DemiBold
                        }
                        Text {
                            id: timeText
                            visible: row.rowKind === "chat"
                            anchors.right: parent.right
                            anchors.rightMargin: 22
                            anchors.baseline: nameText.baseline
                            text: row.time
                            color: row.unread > 0 && !row.muted ? t.accent : t.text3
                            font.pixelSize: 12
                            font.weight: row.unread > 0 ? Font.DemiBold : Font.Normal
                        }
                        Text {
                            id: draftTag
                            visible: row.draft && !row.typing
                            anchors.left: nameText.left
                            anchors.baseline: previewText.baseline
                            text: "Draft:"
                            color: t.accent
                            font.pixelSize: 13
                            font.weight: Font.DemiBold
                        }
                        Text {
                            id: previewText
                            visible: row.rowKind !== "back"
                            anchors.left: draftTag.visible ? draftTag.right : nameText.left
                            anchors.leftMargin: draftTag.visible ? 5 : 0
                            anchors.right: icons.left
                            anchors.rightMargin: 8
                            anchors.top: nameText.bottom
                            anchors.topMargin: 3
                            text: row.preview
                            textFormat: Text.PlainText
                            maximumLineCount: 1
                            elide: Text.ElideRight
                            color: row.typing ? t.accent : (row.unread > 0 ? t.text : t.text2)
                            font.italic: row.typing
                            font.pixelSize: 13
                        }
                        Row {
                            id: icons
                            anchors.right: parent.right
                            anchors.rightMargin: 20
                            y: 32
                            spacing: 6
                            Icon { visible: row.muted; name: "mute"; size: 15; tint: t.text3; anchors.verticalCenter: parent.verticalCenter }
                            Icon { visible: row.pinned; name: "pin"; size: 15; tint: t.text3; anchors.verticalCenter: parent.verticalCenter; rotation: 45 }
                            Rectangle {
                                visible: row.unread > 0
                                height: 18
                                width: Math.max(18, badgeText.implicitWidth + 10)
                                radius: 9
                                color: row.muted || row.rowKind === "archive" ? t.text3 : t.accent
                                Text {
                                    id: badgeText
                                    anchors.centerIn: parent
                                    text: row.unread > 999 ? "999+" : row.unread
                                    color: t.accentFg
                                    font.pixelSize: 11
                                    font.weight: Font.Bold
                                }
                            }
                        }
                        MouseArea {
                            id: ma
                            anchors.fill: parent
                            hoverEnabled: true
                            acceptedButtons: Qt.LeftButton | Qt.RightButton
                            onClicked: (mouse) => {
                                if (mouse.button === Qt.RightButton) {
                                    if (row.rowKind === "chat") chatMenu.openFor(row.jid, row.pinned, row.muted, row.archived, row.unread)
                                    return
                                }
                                chatList.activate(row.index)
                                if (row.rowKind === "chat" || row.rowKind === "contact") composer.forceActiveFocus()
                            }
                        }
                    }
                }

                // status line
                Rectangle {
                    Layout.fillWidth: true
                    Layout.preferredHeight: root.statusText !== "" ? 34 : 0
                    visible: root.statusText !== ""
                    color: t.panel
                    Rectangle { width: parent.width; height: 1; color: t.line }
                    Text {
                        anchors.fill: parent
                        anchors.leftMargin: 16
                        anchors.rightMargin: 16
                        verticalAlignment: Text.AlignVCenter
                        text: root.statusText
                        color: t.text2
                        font.pixelSize: 12
                        elide: Text.ElideMiddle
                    }
                }
            }
        }

        Rectangle { Layout.fillHeight: true; Layout.preferredWidth: 1; color: t.line }

        // ------------------------------------------------ conversation
        Item {
            Layout.fillWidth: true
            Layout.fillHeight: true

            // subtle dotted backdrop
            Rectangle { anchors.fill: parent; color: t.bg }
            Image {
                anchors.fill: parent
                visible: !root.pageLayout
                fillMode: Image.Tile
                readonly property color c: t.dot
                source: "data:image/svg+xml;utf8," + encodeURIComponent(
                    '<svg xmlns="http://www.w3.org/2000/svg" width="22" height="22"><circle cx="2" cy="2" r="1.1" fill="rgba(' +
                    Math.round(c.r * 255) + ',' + Math.round(c.g * 255) + ',' + Math.round(c.b * 255) + ',' + c.a.toFixed(3) + ')"/></svg>')
            }

            // empty state
            Column {
                anchors.centerIn: parent
                spacing: 14
                visible: root.currentJid === ""
                AppMark { anchors.horizontalCenter: parent.horizontalCenter; size: 72 }
                Text { anchors.horizontalCenter: parent.horizontalCenter; text: "stanza"; color: t.text; font.pixelSize: 28; font.weight: Font.Bold; font.letterSpacing: -0.8 }
                Text { anchors.horizontalCenter: parent.horizontalCenter; text: "Pick a chat on the left, or press Ctrl+K to jump to one."; color: t.text2; font.pixelSize: 14 }
            }

            ColumnLayout {
                anchors.fill: parent
                spacing: 0
                visible: root.currentJid !== ""

                // ---- header
                Rectangle {
                    Layout.fillWidth: true
                    Layout.preferredHeight: 64
                    color: t.panel
                    Avatar {
                        id: hav
                        width: 42; height: 42
                        anchors.left: parent.left
                        anchors.leftMargin: 18
                        anchors.verticalCenter: parent.verticalCenter
                        source: root.currentAvatar
                        initials: root.currentInitials
                        tint: root.currentColor
                    }
                    MouseArea {
                        anchors.left: parent.left
                        anchors.right: headerIcons.left
                        height: parent.height
                        cursorShape: Qt.PointingHandCursor
                        onClicked: root.infoOpen = !root.infoOpen
                    }
                    Column {
                        anchors.left: hav.right
                        anchors.leftMargin: 14
                        anchors.right: headerIcons.left
                        anchors.rightMargin: 8
                        anchors.verticalCenter: parent.verticalCenter
                        spacing: 2
                        Text { width: parent.width; text: root.currentName; color: t.text; font.pixelSize: 16; font.weight: Font.DemiBold; elide: Text.ElideRight }
                        Text {
                            width: parent.width
                            text: root.currentSubtitle
                            color: root.currentTyping ? t.accent : t.text2
                            font.pixelSize: 12
                            elide: Text.ElideRight
                            visible: text !== ""
                        }
                    }
                    Row {
                        id: headerIcons
                        anchors.right: parent.right
                        anchors.rightMargin: 12
                        anchors.verticalCenter: parent.verticalCenter
                        spacing: 2
                        Rectangle {
                            visible: root.currentJid !== ""
                            height: 24
                            width: omemoRow.implicitWidth + 14
                            radius: 12
                            color: root.currentEncrypted ? t.accentSoft : t.field
                            border.width: root.currentEncrypted ? 0 : 1
                            border.color: t.line
                            anchors.verticalCenter: parent.verticalCenter
                            Row {
                                id: omemoRow
                                anchors.centerIn: parent
                                spacing: 4
                                Icon {
                                    name: root.currentEncrypted ? "lock" : "unlock"
                                    size: 13
                                    tint: root.currentEncrypted ? t.accent : t.text3
                                    anchors.verticalCenter: parent.verticalCenter
                                }
                                Text {
                                    text: root.currentEncrypted ? "OMEMO" : "Plaintext"
                                    color: root.currentEncrypted ? t.accent : t.text3
                                    font.pixelSize: 11
                                    font.weight: Font.DemiBold
                                    anchors.verticalCenter: parent.verticalCenter
                                }
                            }
                            TapHandler { onTapped: encryptMenu.popup() }
                            HoverHandler { cursorShape: Qt.PointingHandCursor }
                        }
                        Item { width: 6; height: 1; visible: root.currentJid !== "" }
                        Icon { visible: root.currentMuted; name: "mute"; size: 16; tint: t.text3; anchors.verticalCenter: parent.verticalCenter }
                        Item { width: 6; height: 1; visible: root.currentMuted }
                        IconButton {
                            iconName: "search"
                            tip: "Search in chat (Ctrl+F)"
                            tint: root.findOpen ? t.accent : t.text2
                            onClicked: root.findOpen ? root.closeFind() : root.openFind()
                        }
                        IconButton {
                            iconName: "info"
                            tip: root.currentJid.startsWith("group:") ? "Group info" : "Contact info"
                            tint: root.infoOpen ? t.accent : t.text2
                            onClicked: root.infoOpen = !root.infoOpen
                        }
                        IconButton {
                            iconName: "more"
                            tip: "Chat options"
                            onClicked: chatMenu.openFor(root.currentJid, root.currentPinned, root.currentMuted, root.currentArchived, 0)
                        }
                    }
                    Rectangle { anchors.bottom: parent.bottom; width: parent.width; height: 1; color: t.line }
                }

                // ---- find in chat
                Rectangle {
                    Layout.fillWidth: true
                    Layout.preferredHeight: root.findOpen ? 52 : 0
                    visible: root.findOpen
                    color: t.panel
                    RowLayout {
                        anchors.fill: parent
                        anchors.leftMargin: 16; anchors.rightMargin: 10
                        spacing: 6
                        Rectangle {
                            Layout.fillWidth: true
                            Layout.preferredHeight: 36
                            radius: 8
                            color: t.field
                            border.width: findField.activeFocus ? 1.5 : 0
                            border.color: t.accent
                            Icon { id: findIcon; x: 10; anchors.verticalCenter: parent.verticalCenter; name: "search"; size: 16; tint: t.text3 }
                            TextField {
                                id: findField
                                anchors.left: findIcon.right; anchors.leftMargin: 4
                                anchors.right: findCount.left; anchors.rightMargin: 8
                                anchors.verticalCenter: parent.verticalCenter
                                placeholderText: "Search in this chat"
                                placeholderTextColor: t.text3
                                color: t.text
                                selectionColor: t.accent
                                selectedTextColor: t.accentFg
                                font.pixelSize: 14
                                background: null
                                onTextChanged: findTimer.restart()
                                Keys.onReturnPressed: (e) => root.findStep(e.modifiers & Qt.ShiftModifier ? -1 : 1)
                                Keys.onEnterPressed: (e) => root.findStep(e.modifiers & Qt.ShiftModifier ? -1 : 1)
                                Keys.onUpPressed: root.findStep(1)
                                Keys.onDownPressed: root.findStep(-1)
                                Keys.onEscapePressed: root.closeFind()
                                Timer { id: findTimer; interval: 200; onTriggered: root.call("find", findField.text) }
                            }
                            Text {
                                id: findCount
                                anchors.right: parent.right; anchors.rightMargin: 12
                                anchors.verticalCenter: parent.verticalCenter
                                visible: findField.text.trim() !== ""
                                text: root.findHits.length === 0 ? "No matches"
                                    : (root.findIdx + 1) + " of " + root.findHits.length + (root.findHits.length >= 1000 ? "+" : "")
                                color: root.findHits.length === 0 ? t.danger : t.text3
                                font.pixelSize: 12
                            }
                        }
                        IconButton { iconName: "up"; tip: "Older (Enter)"; enabled: root.findHits.length > 1; opacity: enabled ? 1 : 0.4; onClicked: root.findStep(1) }
                        IconButton { iconName: "down"; tip: "Newer (Shift+Enter)"; enabled: root.findHits.length > 1; opacity: enabled ? 1 : 0.4; onClicked: root.findStep(-1) }
                        IconButton { iconName: "x"; tip: "Close (Esc)"; onClicked: root.closeFind() }
                    }
                    Rectangle { anchors.bottom: parent.bottom; width: parent.width; height: 1; color: t.line }
                }

                // ---- messages (bottom-to-top: index 0 is the newest)
                Item {
                    Layout.fillWidth: true
                    Layout.fillHeight: true

                    ListView {
                        id: msgList
                        WheelScroll { id: msgWheel; flick: msgList; onStarted: msgList.follow = false; onScrolled: msgList.follow = msgList.fromEnd() < 6 }
                        anchors.fill: parent
                        clip: true
                        model: messageModel
                        verticalLayoutDirection: ListView.BottomToTop
                        spacing: root.pageLayout ? 0 : 2   // page rows touch, so own runs are one band
                        boundsBehavior: Flickable.StopAtBounds
                        ScrollBar.vertical: ScrollBar {
                            policy: ScrollBar.AsNeeded
                            onPressedChanged: msgList.follow = !pressed && msgList.fromEnd() < 6
                        }
                        bottomMargin: 12
                        topMargin: 12
                        // the top (oldest end) is the flickable's beginning
                        onAtYBeginningChanged: if (atYBeginning && count > 0 && root.hasMore) root.call("more")
                        readonly property real maxBubble: Math.min(width * 0.7, 640)
                        // distance between the viewport bottom and the newest message
                        function fromEnd() { return originY + contentHeight + bottomMargin - contentY - height }
                        readonly property bool atBottom: count === 0 || follow
                        // at the bottom → stay at the bottom when content grows
                        property bool follow: true
                        // only user scrolling (drag, flick, wheel, scrollbar) changes follow
                        onMovementStarted: follow = false
                        onMovementEnded: follow = fromEnd() < 6
                        onContentHeightChanged: if (follow) Qt.callLater(scrollToEnd)
                        onHeightChanged: if (follow) Qt.callLater(scrollToEnd)
                        function scrollToEnd() {
                            follow = true
                            positionViewAtBeginning()
                            if (fromEnd() > 0.5 && contentHeight > height) contentY = originY + contentHeight + bottomMargin - height
                        }

                        delegate: Column {
                            id: msg
                            required property string msgId
                            required property bool fromMe
                            required property string body
                            required property string plain
                            required property string time
                            required property int status
                            required property string kind
                            required property string media
                            required property string duration
                            required property string senderName
                            required property string senderColor
                            required property bool showSender
                            required property string avatar
                            required property string initials
                            required property string dayHeader
                            required property string unreadMarker
                            required property string quoteId
                            required property string quoteName
                            required property string quoteText
                            required property string quoteColor
                            required property string quoteThumb
                            required property bool quoteVideo
                            required property string reactions
                            required property bool edited
                            required property bool deleted
                            required property bool first
                            required property bool forwarded
                            required property string fileInfo
                            required property string preview
                            required property string snippet
                            required property string viewKind
                            required property string local
                            required property string linkUrl
                            required property string linkTitle
                            required property string linkDesc
                            required property string linkSite
                            required property string linkImage
                            required property bool linkVideo
                            readonly property string fileName: kind === "document" ? plain.split("\n")[0].replace(/^📄 /, "") : ""
                            // tap on media: built-in viewer for pictures/videos, else default app
                            function activate() {
                                if (viewKind !== "") viewer.show(msgId, viewKind, kind === "document" ? preview : media, fileName)
                                else root.call("openMedia", msgId)
                            }
                            width: ListView.view.width
                            spacing: 0
                            readonly property bool group: root.currentJid.startsWith("group:")
                            readonly property bool sticker: kind === "sticker" && !deleted
                            readonly property bool visualMedia: (kind === "image" || kind === "video" || kind === "sticker") && !deleted
                            readonly property bool mediaOnly: visualMedia && body === "" && quoteId === "" && !showSender
                            readonly property string who: fromMe ? "You" : (senderName !== "" ? senderName : root.currentName)
                            readonly property color fg: fromMe && !page ? t.outText : t.text
                            // page layout: one column, a name + picture per run, no bubbles
                            readonly property bool page: root.pageLayout
                            readonly property real maxW: page ? Math.max(200, Math.min(msgList.width - 72 - 64, 680)) : msgList.maxBubble
                            readonly property real colX: 72

                            function menu() { msgMenu.openFor(msg) }

                            // day separator
                            Item {
                                width: parent.width
                                height: msg.dayHeader !== "" ? 46 : 0
                                visible: height > 0
                                Row {
                                    visible: msg.page
                                    x: msg.colX; y: 22
                                    spacing: 12
                                    Text { id: dayPageText; text: msg.dayHeader; color: t.text3; font.pixelSize: 12; font.weight: Font.DemiBold; anchors.verticalCenter: parent.verticalCenter }
                                    Rectangle { width: msgList.width - msg.colX - dayPageText.width - 12 - 28; height: 1; color: t.line; anchors.verticalCenter: parent.verticalCenter }
                                }
                                Rectangle {
                                    visible: !msg.page
                                    anchors.centerIn: parent
                                    width: dayText.implicitWidth + 24
                                    height: 26
                                    radius: 13
                                    color: t.raised
                                    border.width: 1
                                    border.color: t.line
                                    Text { id: dayText; anchors.centerIn: parent; text: msg.dayHeader; color: t.text2; font.pixelSize: 12; font.weight: Font.Medium }
                                }
                            }
                            // unread separator
                            Item {
                                width: parent.width
                                height: msg.unreadMarker !== "" ? 40 : 0
                                visible: height > 0
                                Rectangle { anchors.verticalCenter: parent.verticalCenter; x: 24; width: parent.width - 48; height: 1; color: t.accent; opacity: 0.5 }
                                Rectangle {
                                    anchors.centerIn: parent
                                    width: unreadText.implicitWidth + 20; height: 22; radius: 11
                                    color: t.accentSoft
                                    Text { id: unreadText; anchors.centerIn: parent; text: msg.unreadMarker; color: t.accent; font.pixelSize: 12; font.weight: Font.DemiBold }
                                }
                            }

                            Item { width: 1; height: msg.first ? (msg.page ? 10 : 6) : 0 }

                            Item {
                                id: row
                                width: parent.width
                                height: msg.page ? bubble.height + (reactionPill.visible ? 30 : 0) + 4
                                                 : bubble.height + (reactionPill.visible ? 18 : 0)
                                // hover over the whole row, so the action button beside the bubble stays reachable
                                HoverHandler { id: bubbleHover }

                                // page layout: own runs are tinted, rows light up on hover and when jumped to
                                Rectangle {
                                    visible: msg.page
                                    anchors.fill: parent
                                    anchors.topMargin: msg.first ? -6 : 0
                                    color: root.flashId === msg.msgId || root.findId === msg.msgId ? t.accentSoft : msg.fromMe ? t.ownTint : "transparent"
                                    Rectangle { anchors.fill: parent; color: t.text; opacity: bubbleHover.hovered ? 0.035 : 0 }
                                }
                                // page layout: one column at the right edge with each message's ticks
                                // (and its time on hover), level with its first line
                                Row {
                                    visible: msg.page
                                    anchors.right: parent.right; anchors.rightMargin: 58
                                    y: bubble.y + content.y + (runHead.visible ? runHead.height + content.spacing : 0)
                                       + (fwdLabel.visible ? fwdLabel.height + content.spacing : 0) + 2
                                    spacing: 4
                                    Text { visible: bubbleHover.hovered; text: msg.time; color: t.text3; font.pixelSize: 11; anchors.verticalCenter: parent.verticalCenter }
                                    Icon {
                                        visible: msg.fromMe && !msg.deleted
                                        anchors.verticalCenter: parent.verticalCenter
                                        name: msg.status === 0 ? "check" : "checks"; size: 14
                                        tint: msg.status === 2 ? t.read : t.text3
                                    }
                                }

                                Avatar {
                                    visible: msg.page ? msg.first : msg.showSender
                                    width: msg.page ? 36 : 32; height: width
                                    x: msg.page ? msg.colX - width - 14 : 16
                                    anchors.top: bubble.top
                                    anchors.topMargin: msg.page ? 2 : 0
                                    source: msg.avatar
                                    initials: msg.initials
                                    tint: msg.fromMe ? "#c8692f" : msg.senderColor
                                }

                                Rectangle {
                                    id: bubble
                                    readonly property real pad: msg.page ? 0 : msg.sticker || msg.mediaOnly ? 4 : 10
                                    x: msg.page ? msg.colX : msg.fromMe ? parent.width - width - 20 : (msg.group ? 58 : 20)
                                    y: msg.page ? 2 : 0
                                    width: content.width + 2 * pad
                                    height: content.height + 2 * pad - (msg.sticker || msg.page ? 0 : 2)
                                    radius: 14
                                    color: msg.sticker || msg.page ? "transparent" : (msg.fromMe ? t.outBubble : t.raised)
                                    border.width: (root.flashId === msg.msgId || root.findId === msg.msgId) && !msg.page ? 2 : 0
                                    border.color: t.accent

                                    // the corner pointing at the sender is sharp on the first bubble of a run
                                    Rectangle {
                                        visible: msg.first && !msg.sticker && !msg.page
                                        width: 14; height: 14
                                        x: msg.fromMe ? parent.width - width : 0
                                        color: parent.color
                                        radius: 3
                                        z: -1
                                    }

                                    Timer {
                                        running: root.flashId === msg.msgId
                                        interval: 1600
                                        onTriggered: root.flashId = ""
                                    }
                                    TapHandler {
                                        acceptedButtons: Qt.RightButton
                                        onTapped: msg.menu()
                                    }
                                    TapHandler {
                                        acceptedButtons: Qt.LeftButton
                                        onDoubleTapped: if (!msg.deleted) root.replyTo(msg)
                                    }

                                    Column {
                                        id: content
                                        x: bubble.pad
                                        y: bubble.pad - (msg.sticker || msg.page ? 0 : 2)
                                        spacing: msg.page ? 4 : 5
                                        width: Math.max(sender.visible ? Math.min(sender.implicitWidth, msg.maxW) : 0,
                                                        runHead.visible ? Math.min(runHead.implicitWidth, msg.maxW) : 0,
                                                        quote.visible ? Math.min(Math.max(quoteNameText.implicitWidth, quoteBody.implicitWidth) + 22 + (quoteThumbBox.visible ? 54 : 0), msg.maxW) : 0,
                                                        mediaBox.visible ? mediaBox.width : 0,
                                                        docCard.visible ? docCard.width : 0,
                                                        linkCard.visible ? linkCard.width : 0,
                                                        audio.visible ? audio.width : 0,
                                                        textBody.visible ? textBody.width : 0,
                                                        deletedText.visible ? deletedText.implicitWidth : 0,
                                                        meta.visible && !meta.overlay ? meta.implicitWidth : 0,
                                                        fwdLabel.visible ? fwdLabel.implicitWidth : 0)

                                        // page layout: name and time open each run
                                        Row {
                                            id: runHead
                                            visible: msg.page && msg.first
                                            spacing: 8
                                            Text {
                                                text: msg.fromMe ? "You" : msg.senderName
                                                color: msg.fromMe ? t.accent : root.nameInk(msg.senderColor)
                                                font.pixelSize: 14; font.weight: Font.DemiBold
                                                elide: Text.ElideRight
                                                width: Math.min(implicitWidth, msg.maxW - 60)
                                            }
                                            Text { text: msg.time; color: t.text3; font.pixelSize: 12; anchors.baseline: parent.children[0].baseline }
                                        }

                                        Row {
                                            id: fwdLabel
                                            visible: msg.forwarded && !msg.deleted
                                            spacing: 5
                                            Icon { name: "forward"; size: 14; tint: t.text3; anchors.verticalCenter: parent.verticalCenter }
                                            Text { text: "Forwarded"; color: t.text3; font.pixelSize: 12; font.italic: true; anchors.verticalCenter: parent.verticalCenter }
                                        }

                                        Text {
                                            id: sender
                                            visible: msg.showSender && !msg.sticker && !msg.page
                                            text: msg.senderName
                                            color: root.nameInk(msg.senderColor)
                                            font.pixelSize: 13
                                            font.weight: Font.DemiBold
                                            elide: Text.ElideRight
                                            width: Math.min(implicitWidth, msg.maxW)
                                        }

                                        // quoted message
                                        Rectangle {
                                            id: quote
                                            visible: msg.quoteId !== "" && !msg.deleted
                                            width: parent.width
                                            height: Math.max(quoteCol.height + 12, quoteThumbBox.visible ? 56 : 0)
                                            radius: 8
                                            color: msg.fromMe && !msg.page ? Qt.rgba(0, 0, 0, t.dark ? 0.22 : 0.06) : t.field
                                            clip: true
                                            Rectangle { width: 4; height: parent.height; color: msg.quoteColor }
                                            Column {
                                                id: quoteCol
                                                x: 12
                                                anchors.verticalCenter: parent.verticalCenter
                                                width: parent.width - 18 - (quoteThumbBox.visible ? 54 : 0)
                                                spacing: 1
                                                Text { id: quoteNameText; text: msg.quoteName; color: root.nameInk(msg.quoteColor); font.pixelSize: 12; font.weight: Font.DemiBold; elide: Text.ElideRight; width: parent.width }
                                                Text { id: quoteBody; text: msg.quoteText; color: t.text2; font.pixelSize: 13; maximumLineCount: 2; elide: Text.ElideRight; wrapMode: Text.Wrap; width: parent.width; textFormat: Text.PlainText }
                                            }
                                            Image {
                                                id: quoteThumbBox
                                                visible: msg.quoteThumb !== "" && status !== Image.Error
                                                anchors.right: parent.right
                                                anchors.top: parent.top
                                                anchors.bottom: parent.bottom
                                                width: 56
                                                source: msg.quoteThumb
                                                sourceSize.width: 112; sourceSize.height: 112
                                                fillMode: Image.PreserveAspectCrop
                                                asynchronous: true
                                                Rectangle {
                                                    visible: msg.quoteVideo
                                                    anchors.centerIn: parent
                                                    width: 24; height: 24; radius: 12
                                                    color: Qt.rgba(0, 0, 0, 0.6)
                                                    Icon { anchors.centerIn: parent; anchors.horizontalCenterOffset: 1; name: "play"; size: 13; tint: "white" }
                                                }
                                            }
                                            TapHandler { onTapped: root.jumpTo(msg.quoteId) }
                                            HoverHandler { cursorShape: Qt.PointingHandCursor }
                                        }

                                        // images, video thumbnails, stickers
                                        Item {
                                            id: mediaBox
                                            visible: msg.visualMedia
                                            readonly property real maxH: msg.page ? 380 : 440
                                            // page layout: wide pictures use the column, tall ones keep their shape
                                            width: msg.sticker ? 170 : !msg.page ? Math.min(330, msg.maxW)
                                                 : img.status === Image.Ready && img.implicitHeight > 0
                                                   ? Math.min(480, msg.maxW, maxH * img.implicitWidth / img.implicitHeight) : Math.min(480, msg.maxW)
                                            height: msg.sticker ? 170 : (img.status === Image.Ready && img.implicitWidth > 0
                                                    ? Math.min(width * img.implicitHeight / img.implicitWidth, maxH) : width * 0.62)
                                            Rectangle {
                                                anchors.fill: parent; radius: 10
                                                color: t.field
                                                visible: img.status !== Image.Ready && !msg.sticker
                                                Icon { anchors.centerIn: parent; visible: msg.kind !== "video"; name: "download"; size: 26; tint: t.text3 }
                                            }
                                            Image {
                                                id: img
                                                anchors.fill: parent
                                                source: msg.media
                                                asynchronous: true
                                                fillMode: msg.sticker ? Image.PreserveAspectFit : Image.PreserveAspectCrop
                                                smooth: true
                                                mipmap: true
                                            }
                                            Rectangle {
                                                visible: msg.kind === "video"
                                                anchors.centerIn: parent
                                                width: 56; height: 56; radius: 28
                                                color: Qt.rgba(0, 0, 0, 0.55)
                                                Icon { anchors.centerIn: parent; anchors.horizontalCenterOffset: 2; name: "play"; size: 24; tint: "white" }
                                            }
                                            TapHandler { onTapped: msg.activate() }
                                            HoverHandler { cursorShape: Qt.PointingHandCursor }
                                        }

                                        // voice messages / audio: inline player
                                        Row {
                                            id: audio
                                            visible: (msg.kind === "voice" || msg.kind === "audio") && !msg.deleted
                                            spacing: 10
                                            property bool wantPlay: false
                                            MediaPlayer {
                                                id: player
                                                source: audio.visible && msg.media !== "" && !msg.media.endsWith("_thumb.jpg") ? msg.media : ""
                                                audioOutput: AudioOutput {}
                                                onSourceChanged: if (audio.wantPlay && source != "") { audio.wantPlay = false; play() }
                                            }
                                            AbstractButton {
                                                id: playBtn
                                                width: 42; height: 42
                                                anchors.verticalCenter: parent.verticalCenter
                                                hoverEnabled: true
                                                background: Rectangle { radius: 21; color: playBtn.hovered ? Qt.lighter(t.accent, 1.1) : t.accent }
                                                contentItem: Item {
                                                    BusyIndicator { anchors.centerIn: parent; running: audio.wantPlay; visible: running; width: 30; height: 30 }
                                                    Icon {
                                                        visible: !audio.wantPlay
                                                        anchors.centerIn: parent
                                                        anchors.horizontalCenterOffset: player.playbackState === MediaPlayer.PlayingState ? 0 : 1
                                                        name: player.playbackState === MediaPlayer.PlayingState ? "pause" : "play"
                                                        size: 18; tint: t.accentFg
                                                    }
                                                }
                                                onClicked: {
                                                    if (player.source == "") { audio.wantPlay = true; root.call("loadAudio", msg.msgId); return }
                                                    if (player.playbackState === MediaPlayer.PlayingState) player.pause(); else player.play()
                                                }
                                            }
                                            Column {
                                                anchors.verticalCenter: parent.verticalCenter
                                                spacing: 0
                                                Slider {
                                                    id: seek
                                                    width: 200
                                                    height: 22
                                                    from: 0
                                                    to: Math.max(1, player.duration)
                                                    value: player.position
                                                    enabled: player.source != ""
                                                    onMoved: player.position = value
                                                    background: Rectangle {
                                                        x: seek.leftPadding; y: seek.topPadding + seek.availableHeight / 2 - 2
                                                        width: seek.availableWidth; height: 4; radius: 2
                                                        color: msg.fromMe && !msg.page ? Qt.rgba(1, 1, 1, 0.18) : t.line
                                                        Rectangle { width: seek.visualPosition * parent.width; height: 4; radius: 2; color: t.accent }
                                                    }
                                                    handle: Rectangle {
                                                        x: seek.leftPadding + seek.visualPosition * (seek.availableWidth - 12)
                                                        y: seek.topPadding + seek.availableHeight / 2 - 6
                                                        width: 12; height: 12; radius: 6
                                                        color: t.accent
                                                    }
                                                }
                                                Row {
                                                    spacing: 5
                                                    leftPadding: 4
                                                    Icon { name: "mic"; size: 12; tint: t.text3; visible: msg.kind === "voice"; anchors.verticalCenter: parent.verticalCenter }
                                                    Text {
                                                        text: player.playbackState !== MediaPlayer.StoppedState
                                                              ? Math.floor(player.position / 60000) + ":" + ("0" + Math.floor(player.position / 1000) % 60).slice(-2)
                                                              : msg.duration
                                                        color: t.text3
                                                        font.pixelSize: 11
                                                    }
                                                }
                                            }
                                        }

                                        Text {
                                            id: deletedText
                                            visible: msg.deleted
                                            text: "This message was deleted"
                                            color: t.text3
                                            font.italic: true
                                            font.pixelSize: 14
                                        }

                                        // document: inline preview + file card
                                        Rectangle {
                                            id: docCard
                                            visible: msg.kind === "document" && !msg.deleted
                                            width: Math.min(320, msg.maxW)
                                            height: docCol.height
                                            radius: 10
                                            clip: true
                                            color: msg.fromMe && !msg.page ? Qt.rgba(0, 0, 0, t.dark ? 0.22 : 0.06) : t.field
                                            readonly property string icon: root.fileIcon(msg.fileName)
                                            Column {
                                                id: docCol
                                                width: parent.width
                                                // first page / frame / picture
                                                Item {
                                                    width: parent.width
                                                    height: docImg.status === Image.Ready && docImg.implicitWidth > 0
                                                            ? Math.min(width * docImg.implicitHeight / docImg.implicitWidth, 260) : 0
                                                    visible: height > 0
                                                    clip: true
                                                    Image {
                                                        id: docImg
                                                        width: parent.width
                                                        height: width * implicitHeight / Math.max(1, implicitWidth)
                                                        source: msg.kind === "document" ? msg.preview : ""
                                                        asynchronous: true
                                                        smooth: true
                                                        mipmap: true
                                                    }
                                                    Rectangle { // fade into the card for cut-off pages
                                                        visible: docImg.height > parent.height + 1
                                                        anchors.bottom: parent.bottom
                                                        width: parent.width; height: 36
                                                        gradient: Gradient {
                                                            GradientStop { position: 0; color: "transparent" }
                                                            GradientStop { position: 1; color: Qt.rgba(0, 0, 0, 0.18) }
                                                        }
                                                    }
                                                    Rectangle {
                                                        visible: msg.viewKind === "video"
                                                        anchors.centerIn: parent
                                                        width: 48; height: 48; radius: 24
                                                        color: Qt.rgba(0, 0, 0, 0.55)
                                                        Icon { anchors.centerIn: parent; anchors.horizontalCenterOffset: 2; name: "play"; size: 20; tint: "white" }
                                                    }
                                                    Rectangle { anchors.bottom: parent.bottom; width: parent.width; height: 1; color: t.line }
                                                }
                                                // text files: the first lines
                                                Rectangle {
                                                    width: parent.width
                                                    visible: msg.snippet !== ""
                                                    height: visible ? snippetText.height + 20 : 0
                                                    color: Qt.rgba(0, 0, 0, t.dark ? 0.18 : 0.04)
                                                    Text {
                                                        id: snippetText
                                                        x: 12; y: 10
                                                        width: parent.width - 24
                                                        text: msg.snippet
                                                        textFormat: Text.PlainText
                                                        color: t.text2
                                                        font.family: "JetBrains Mono, Fira Code, DejaVu Sans Mono, monospace"
                                                        font.pixelSize: 11
                                                        lineHeight: 1.15
                                                        elide: Text.ElideRight
                                                        wrapMode: Text.NoWrap
                                                        maximumLineCount: 10
                                                    }
                                                    Rectangle { anchors.bottom: parent.bottom; width: parent.width; height: 1; color: t.line }
                                                }
                                                Item {
                                                    width: parent.width
                                                    height: 58
                                                    Rectangle {
                                                        id: docIcon
                                                        x: 10; anchors.verticalCenter: parent.verticalCenter
                                                        width: 38; height: 38; radius: 9
                                                        color: t.accentSoft
                                                        Icon { anchors.centerIn: parent; name: docCard.icon; size: 19; tint: t.accent }
                                                    }
                                                    Column {
                                                        anchors.left: docIcon.right; anchors.leftMargin: 12
                                                        anchors.right: docDl.left; anchors.rightMargin: 8
                                                        anchors.verticalCenter: parent.verticalCenter
                                                        spacing: 2
                                                        Text {
                                                            width: parent.width
                                                            text: msg.fileName
                                                            color: msg.fg
                                                            font.pixelSize: 14
                                                            font.weight: Font.Medium
                                                            elide: Text.ElideMiddle
                                                        }
                                                        Text {
                                                            width: parent.width
                                                            visible: text !== ""
                                                            text: msg.fileInfo
                                                            color: t.text3
                                                            font.pixelSize: 12
                                                            elide: Text.ElideRight
                                                        }
                                                    }
                                                    IconButton {
                                                        id: docDl
                                                        anchors.right: parent.right; anchors.rightMargin: 6
                                                        anchors.verticalCenter: parent.verticalCenter
                                                        size: 34; iconSize: 18
                                                        iconName: "download"; tip: "Save…"
                                                        onClicked: root.call("save", msg.msgId)
                                                    }
                                                }
                                            }
                                            TapHandler {
                                                // the save button handles its own clicks
                                                onTapped: (ev) => { if (ev.position.x < docDl.x + docCol.x || ev.position.y < docCol.height - 58) msg.activate() }
                                            }
                                            HoverHandler { cursorShape: Qt.PointingHandCursor }
                                        }

                                        // view-once media card
                                        Rectangle {
                                            id: viewOnceCard
                                            visible: msg.kind === "viewonce" && !msg.deleted
                                            width: Math.min(260, msg.maxW)
                                            height: 46
                                            radius: 10
                                            color: msg.viewKind !== "" ? t.accentSoft : t.field
                                            border.width: 1
                                            border.color: msg.viewKind !== "" ? t.accent : t.line
                                            Row {
                                                anchors.verticalCenter: parent.verticalCenter
                                                x: 12
                                                spacing: 10
                                                Icon { name: "eye"; size: 18; tint: msg.viewKind !== "" ? t.accent : t.text3; anchors.verticalCenter: parent.verticalCenter }
                                                Text {
                                                    text: msg.fileInfo !== "" ? msg.fileInfo : (msg.viewKind !== "" ? "View-once media" : "Viewed")
                                                    color: msg.viewKind !== "" ? t.accent : t.text3
                                                    font.pixelSize: 13
                                                    font.weight: Font.Medium
                                                    anchors.verticalCenter: parent.verticalCenter
                                                }
                                            }
                                            TapHandler { enabled: msg.viewKind !== ""; onTapped: msg.activate() }
                                            HoverHandler { cursorShape: msg.viewKind !== "" ? Qt.PointingHandCursor : Qt.ArrowCursor }
                                        }

                                        // hidden measurer: unwrapped text width
                                        Text { id: measure; visible: false; text: textBody.text; textFormat: Text.RichText; font.pixelSize: 15; font.family: root.font.family }
                                        TextEdit {
                                            id: textBody
                                            readonly property string shown: msg.kind === "document" ? msg.body.split("<br>").slice(1).join("<br>") : msg.body
                                            visible: shown !== "" && !msg.deleted
                                            width: Math.min(measure.implicitWidth + 2, msg.maxW)
                                            text: "<style>a { color: " + t.link + "; text-decoration: none; }</style>" + shown
                                            textFormat: TextEdit.RichText
                                            wrapMode: TextEdit.Wrap
                                            readOnly: true
                                            selectByMouse: true
                                            color: msg.fg
                                            selectionColor: t.accent
                                            selectedTextColor: t.accentFg
                                            font.pixelSize: 15
                                            onLinkActivated: (link) => root.call("link", link)
                                            HoverHandler { cursorShape: textBody.hoveredLink !== "" ? Qt.PointingHandCursor : Qt.IBeamCursor }
                                        }

                                        // link preview card
                                        Rectangle {
                                            id: linkCard
                                            visible: msg.linkUrl !== "" && (msg.linkTitle !== "" || msg.linkImage !== "")
                                            // big picture for videos and wide images, a square thumb otherwise
                                            readonly property bool big: msg.linkImage !== "" && (msg.linkVideo ||
                                                    lImg.status === Image.Ready && lImg.implicitWidth >= 400 && lImg.implicitWidth >= lImg.implicitHeight * 1.3)
                                            width: Math.min(big ? 360 : 340, msg.maxW)
                                            height: lCol.height
                                            radius: 10
                                            clip: true
                                            color: msg.fromMe && !msg.page ? Qt.rgba(0, 0, 0, t.dark ? 0.22 : 0.06) : t.field
                                            Rectangle { width: 3; height: parent.height; color: t.accent; visible: !linkCard.big }
                                            Column {
                                                id: lCol
                                                width: parent.width
                                                Item {
                                                    width: parent.width
                                                    height: linkCard.big ? Math.round(width * 9 / 16) : 0
                                                    visible: linkCard.big
                                                    clip: true
                                                    Image {
                                                        id: lImg
                                                        anchors.fill: parent
                                                        source: msg.linkImage
                                                        fillMode: Image.PreserveAspectCrop
                                                        asynchronous: true
                                                        smooth: true
                                                        mipmap: true
                                                    }
                                                    Rectangle {
                                                        visible: msg.linkVideo
                                                        anchors.centerIn: parent
                                                        width: 64; height: 44; radius: 12
                                                        color: msg.linkSite === "YouTube" ? "#e62117" : Qt.rgba(0, 0, 0, 0.6)
                                                        Icon { anchors.centerIn: parent; anchors.horizontalCenterOffset: 1; name: "play"; size: 20; tint: "white" }
                                                    }
                                                }
                                                Item {
                                                    width: parent.width
                                                    height: Math.max(lText.height, linkCard.big || msg.linkImage === "" ? 0 : 64) + 20
                                                    Image {
                                                        id: lThumb
                                                        visible: !linkCard.big && msg.linkImage !== ""
                                                        anchors.right: parent.right; anchors.rightMargin: 10
                                                        anchors.verticalCenter: parent.verticalCenter
                                                        width: 64; height: 64
                                                        source: visible ? msg.linkImage : ""
                                                        sourceSize.width: 128
                                                        fillMode: Image.PreserveAspectCrop
                                                        asynchronous: true
                                                    }
                                                    Column {
                                                        id: lText
                                                        x: linkCard.big ? 12 : 14
                                                        anchors.verticalCenter: parent.verticalCenter
                                                        width: parent.width - x - (lThumb.visible ? 64 + 22 : 12)
                                                        spacing: 3
                                                        Text {
                                                            width: parent.width
                                                            text: msg.linkSite
                                                            color: t.text3; font.pixelSize: 11
                                                            elide: Text.ElideRight; textFormat: Text.PlainText
                                                        }
                                                        Text {
                                                            width: parent.width
                                                            visible: text !== ""
                                                            text: msg.linkTitle
                                                            color: msg.fg; font.pixelSize: 14; font.weight: Font.DemiBold
                                                            wrapMode: Text.Wrap; maximumLineCount: 2; elide: Text.ElideRight
                                                            textFormat: Text.PlainText
                                                        }
                                                        Text {
                                                            width: parent.width
                                                            visible: text !== ""
                                                            text: msg.linkDesc
                                                            color: t.text2; font.pixelSize: 12
                                                            wrapMode: Text.Wrap; maximumLineCount: linkCard.big ? 2 : 3; elide: Text.ElideRight
                                                            textFormat: Text.PlainText
                                                        }
                                                    }
                                                }
                                            }
                                            TapHandler { onTapped: root.call("link", msg.linkUrl) }
                                            HoverHandler { cursorShape: Qt.PointingHandCursor }
                                            ToolTip.visible: lHover.hovered
                                            ToolTip.delay: 800
                                            ToolTip.text: msg.linkUrl
                                            HoverHandler { id: lHover }
                                        }

                                        Row {
                                            id: meta
                                            // over images without caption, the time floats on the picture
                                            readonly property bool overlay: msg.mediaOnly && !msg.sticker && !msg.page
                                            anchors.right: msg.page ? undefined : parent.right
                                            spacing: 3
                                            visible: msg.page ? msg.edited && !msg.deleted : !msg.sticker && !overlay
                                            Text { visible: msg.edited && !msg.deleted; text: msg.page ? "edited" : "edited ·"; color: t.text3; font.pixelSize: 11; anchors.verticalCenter: parent.verticalCenter }
                                            Text { visible: !msg.page; text: msg.time; color: t.text3; font.pixelSize: 11; anchors.verticalCenter: parent.verticalCenter }
                                            Icon {
                                                visible: msg.fromMe && !msg.deleted && !msg.page
                                                anchors.verticalCenter: parent.verticalCenter
                                                name: msg.status === 0 ? "check" : "checks"
                                                size: 15
                                                tint: msg.status === 2 ? t.read : t.text3
                                            }
                                        }
                                    }

                                    // time on top of caption-less images / stickers
                                    Rectangle {
                                        visible: (msg.mediaOnly || msg.sticker) && !msg.page
                                        anchors.right: parent.right
                                        anchors.bottom: parent.bottom
                                        anchors.margins: 10
                                        width: ovRow.implicitWidth + 12
                                        height: 20
                                        radius: 10
                                        color: Qt.rgba(0, 0, 0, 0.5)
                                        Row {
                                            id: ovRow
                                            anchors.centerIn: parent
                                            spacing: 3
                                            Text { text: msg.time; color: "white"; font.pixelSize: 11; anchors.verticalCenter: parent.verticalCenter }
                                            Icon {
                                                visible: msg.fromMe
                                                anchors.verticalCenter: parent.verticalCenter
                                                name: msg.status === 0 ? "check" : "checks"; size: 14
                                                tint: msg.status === 2 ? t.read : "white"
                                            }
                                        }
                                    }

                                    // hover: quick action button
                                    IconButton {
                                        visible: bubbleHover.hovered && !msg.deleted
                                        anchors.top: parent.top
                                        x: msg.page ? row.width - bubble.x - width - 20 : msg.fromMe ? -width - 4 : parent.width + 4
                                        anchors.topMargin: msg.page ? -1 : 2
                                        size: 30; iconSize: 16; iconName: "down"
                                        tip: "Reply, react, …"
                                        onClicked: msg.menu()
                                    }
                                }

                                // reactions
                                Rectangle {
                                    id: reactionPill
                                    visible: msg.reactions !== "" && !msg.deleted
                                    anchors.top: bubble.bottom
                                    anchors.topMargin: msg.page ? 4 : -6
                                    x: msg.page ? bubble.x : msg.fromMe ? bubble.x + bubble.width - width - 10 : bubble.x + 10
                                    height: 26
                                    width: reactText.implicitWidth + 16
                                    radius: 13
                                    color: t.raised
                                    border.width: 1
                                    border.color: t.line
                                    Text { id: reactText; anchors.centerIn: parent; text: msg.reactions; color: t.text; font.pixelSize: 13 }
                                    TapHandler { onTapped: msg.menu() }
                                }
                            }
                        }
                    }

                    // jump to latest
                    AbstractButton {
                        id: jumpBtn
                        anchors.right: parent.right
                        anchors.bottom: parent.bottom
                        anchors.margins: 18
                        width: 42; height: 42
                        opacity: msgList.atBottom ? 0 : 1
                        visible: opacity > 0
                        Behavior on opacity { NumberAnimation { duration: 150 } }
                        hoverEnabled: true
                        background: Rectangle {
                            radius: 21
                            color: jumpBtn.hovered ? t.hover : t.raised
                            border.width: 1
                            border.color: t.line
                        }
                        contentItem: Item { Icon { anchors.centerIn: parent; name: "down"; size: 20; tint: t.text2 } }
                        onClicked: msgList.scrollToEnd()
                    }

                    // drag & drop
                    DropArea {
                        id: drop
                        anchors.fill: parent
                        onDropped: (d) => { if (d.hasUrls) root.addAttachments(d.urls) }
                        Rectangle {
                            anchors.fill: parent
                            anchors.margins: 16
                            visible: drop.containsDrag
                            radius: 18
                            color: Qt.rgba(t.accent.r, t.accent.g, t.accent.b, 0.10)
                            border.width: 2
                            border.color: t.accent
                            Column {
                                anchors.centerIn: parent
                                spacing: 10
                                Icon { anchors.horizontalCenter: parent.horizontalCenter; name: "clip"; size: 34; tint: t.accent }
                                Text { text: "Drop files to send"; color: t.accent; font.pixelSize: 18; font.weight: Font.DemiBold }
                            }
                        }
                    }
                }

                // ---- composer
                Rectangle {
                    Layout.fillWidth: true
                    Layout.preferredHeight: composerCol.implicitHeight + 24
                    color: t.panel
                    Rectangle { anchors.top: parent.top; width: parent.width; height: 1; color: t.line }

                    ColumnLayout {
                        id: composerCol
                        anchors.left: parent.left
                        anchors.right: parent.right
                        anchors.verticalCenter: parent.verticalCenter
                        anchors.leftMargin: 14
                        anchors.rightMargin: 14
                        spacing: 8

                        // reply / edit banner
                        Rectangle {
                            Layout.fillWidth: true
                            visible: root.replyId !== "" || root.editId !== ""
                            implicitHeight: 50
                            radius: 10
                            color: t.field
                            clip: true
                            Rectangle { width: 4; height: parent.height; color: t.accent }
                            Icon {
                                id: bannerIcon
                                x: 16; anchors.verticalCenter: parent.verticalCenter
                                name: root.editId !== "" ? "edit" : "reply"; size: 18; tint: t.accent
                            }
                            Column {
                                anchors.left: bannerIcon.right
                                anchors.leftMargin: 12
                                anchors.right: bannerThumb.left
                                anchors.rightMargin: 8
                                anchors.verticalCenter: parent.verticalCenter
                                spacing: 2
                                Text {
                                    text: root.editId !== "" ? "Editing message" : "Replying to " + root.replyName
                                    color: t.accent; font.pixelSize: 12; font.weight: Font.DemiBold
                                }
                                Text {
                                    width: parent.width
                                    text: root.editId !== "" ? "Enter to save · Esc to cancel" : root.replyText
                                    color: t.text2; font.pixelSize: 13; elide: Text.ElideRight; maximumLineCount: 1
                                    textFormat: Text.PlainText
                                }
                            }
                            Image {
                                id: bannerThumb
                                readonly property bool shown: root.editId === "" && root.replyThumb !== "" && status !== Image.Error
                                visible: shown
                                anchors.right: bannerClose.left
                                anchors.rightMargin: shown ? 6 : 0
                                anchors.verticalCenter: parent.verticalCenter
                                width: shown ? 40 : 0; height: 40
                                source: root.replyThumb
                                sourceSize.width: 80; sourceSize.height: 80
                                fillMode: Image.PreserveAspectCrop
                                asynchronous: true
                                Rectangle {
                                    visible: root.replyVideo
                                    anchors.centerIn: parent
                                    width: 20; height: 20; radius: 10
                                    color: Qt.rgba(0, 0, 0, 0.6)
                                    Icon { anchors.centerIn: parent; anchors.horizontalCenterOffset: 1; name: "play"; size: 11; tint: "white" }
                                }
                            }
                            IconButton {
                                id: bannerClose
                                anchors.right: parent.right
                                anchors.rightMargin: 6
                                anchors.verticalCenter: parent.verticalCenter
                                iconName: "x"; size: 30; iconSize: 16
                                onClicked: root.cancelCompose()
                            }
                        }

                        // link preview of the message being typed
                        Rectangle {
                            Layout.fillWidth: true
                            visible: root.showComposerLink
                            implicitHeight: 64
                            radius: 10
                            color: t.field
                            clip: true
                            Rectangle { width: 4; height: parent.height; color: t.accent }
                            Image {
                                id: clImg
                                x: 12; anchors.verticalCenter: parent.verticalCenter
                                width: visible ? 48 : 0; height: 48
                                visible: root.linkHasData && root.cLink.image !== ""
                                source: visible ? root.cLink.image : ""
                                sourceSize.width: 96
                                fillMode: Image.PreserveAspectCrop
                                asynchronous: true
                            }
                            Column {
                                anchors.left: clImg.right
                                anchors.leftMargin: 12
                                anchors.right: clClose.left
                                anchors.verticalCenter: parent.verticalCenter
                                spacing: 2
                                Text {
                                    width: parent.width
                                    text: root.linkLoading ? "Loading preview…"
                                          : !root.linkHasData ? "No preview available"
                                          : root.cLink.title !== "" ? root.cLink.title : root.linkHost
                                    color: root.linkHasData ? t.text : t.text2
                                    font.pixelSize: 13; font.weight: root.linkHasData ? Font.DemiBold : Font.Normal
                                    elide: Text.ElideRight; textFormat: Text.PlainText
                                }
                                Text {
                                    width: parent.width
                                    visible: text !== ""
                                    text: root.linkHasData ? root.cLink.desc : ""
                                    color: t.text2; font.pixelSize: 12
                                    elide: Text.ElideRight; maximumLineCount: 1; textFormat: Text.PlainText
                                }
                                Text {
                                    width: parent.width
                                    text: root.linkHasData && root.cLink.site !== "" ? root.cLink.site : root.linkHost
                                    color: t.text3; font.pixelSize: 11
                                    elide: Text.ElideRight; textFormat: Text.PlainText
                                }
                            }
                            IconButton {
                                id: clClose
                                anchors.right: parent.right
                                anchors.rightMargin: 6
                                anchors.verticalCenter: parent.verticalCenter
                                iconName: "x"; size: 30; iconSize: 16; tip: "Send without preview"
                                onClicked: root.linkDismissed = root.linkUrl
                            }
                        }

                        // pending attachments
                        Flow {
                            Layout.fillWidth: true
                            visible: root.attachments.length > 0
                            spacing: 6
                            Repeater {
                                model: root.attachments
                                delegate: Rectangle {
                                    id: att
                                    required property string modelData
                                    required property int index
                                    readonly property string type: root.fileIcon(modelData)
                                    readonly property string frame: root.attachFrames[modelData] === undefined ? "" : root.attachFrames[modelData]
                                    // pictures and videos get a real preview; anything
                                    // that can't be shown stays a file chip
                                    readonly property bool tile: type === "image" ? attThumb.status !== Image.Error
                                                               : type === "video" && root.attachFrames[modelData] !== ""
                                    readonly property real aspect: attThumb.status === Image.Ready && attThumb.implicitHeight > 0
                                                                   ? attThumb.implicitWidth / attThumb.implicitHeight : 1
                                    height: tile ? 132 : 44
                                    width: tile ? Math.max(96, Math.min(126 * aspect + 6, 240)) : chipRow.implicitWidth + 18
                                    radius: tile ? 10 : 12
                                    color: t.field
                                    border.width: 1
                                    border.color: t.line
                                    clip: true

                                    Icon {
                                        anchors.centerIn: parent
                                        visible: att.tile && attThumb.status !== Image.Ready
                                        name: att.type; size: 28; tint: t.text3
                                    }
                                    Image {
                                        id: attThumb
                                        visible: att.tile
                                        anchors.fill: parent
                                        anchors.margins: 3
                                        source: att.type === "image" ? att.modelData : att.frame
                                        sourceSize.height: 264
                                        fillMode: Image.PreserveAspectCrop
                                        asynchronous: true
                                    }
                                    Rectangle {
                                        visible: att.tile && att.type === "video"
                                        anchors.centerIn: parent
                                        width: 40; height: 40; radius: 20
                                        color: Qt.rgba(0, 0, 0, 0.6)
                                        Icon { anchors.centerIn: parent; anchors.horizontalCenterOffset: 2; name: "play"; size: 18; tint: "white" }
                                    }
                                    Rectangle {
                                        visible: att.tile
                                        anchors.left: parent.left; anchors.right: parent.right; anchors.bottom: parent.bottom
                                        anchors.margins: 3
                                        height: 22
                                        color: Qt.rgba(0, 0, 0, 0.6)
                                        Text {
                                            anchors.fill: parent; anchors.leftMargin: 6; anchors.rightMargin: 6
                                            verticalAlignment: Text.AlignVCenter
                                            text: root.fileName(att.modelData)
                                            color: "white"; font.pixelSize: 11
                                            elide: Text.ElideMiddle; textFormat: Text.PlainText
                                        }
                                    }
                                    Rectangle {
                                        visible: att.tile
                                        anchors.right: parent.right; anchors.top: parent.top
                                        anchors.margins: 6
                                        width: 24; height: 24; radius: 12
                                        color: tileCloseHover.hovered ? Qt.rgba(0, 0, 0, 0.85) : Qt.rgba(0, 0, 0, 0.6)
                                        Icon { anchors.centerIn: parent; name: "x"; size: 14; tint: "white" }
                                        HoverHandler { id: tileCloseHover; cursorShape: Qt.PointingHandCursor }
                                        TapHandler {
                                            onTapped: { var l = root.attachments.slice(); l.splice(att.index, 1); root.attachments = l }
                                        }
                                    }

                                    Row {
                                        id: chipRow
                                        visible: !att.tile
                                        anchors.verticalCenter: parent.verticalCenter
                                        x: 6
                                        spacing: 8
                                        Rectangle {
                                            width: 32; height: 32; radius: 7
                                            anchors.verticalCenter: parent.verticalCenter
                                            color: t.accentSoft
                                            Icon { anchors.centerIn: parent; name: att.type; size: 16; tint: t.accent }
                                        }
                                        Text { text: root.fileName(att.modelData); color: t.text; font.pixelSize: 13; anchors.verticalCenter: parent.verticalCenter; elide: Text.ElideMiddle; width: Math.min(implicitWidth, 260) }
                                        Icon {
                                            name: "x"; size: 14; tint: t.text3
                                            anchors.verticalCenter: parent.verticalCenter
                                            TapHandler {
                                                onTapped: { var l = root.attachments.slice(); l.splice(att.index, 1); root.attachments = l }
                                            }
                                        }
                                    }
                                }
                            }
                        }

                        RowLayout {
                            Layout.fillWidth: true
                            spacing: 10

                            // input pill with emoji + attach inside
                            Rectangle {
                                Layout.fillWidth: true
                                Layout.preferredHeight: Math.max(46, Math.min(composer.implicitHeight + 4, 170))
                                radius: 23
                                color: t.field
                                border.width: composer.activeFocus ? 1.5 : 0
                                border.color: Qt.rgba(t.accent.r, t.accent.g, t.accent.b, 0.6)

                                IconButton {
                                    id: emojiBtn
                                    anchors.left: parent.left
                                    anchors.leftMargin: 4
                                    anchors.bottom: parent.bottom
                                    anchors.bottomMargin: 4
                                    iconName: "smile"; tip: "Emoji (Ctrl+E)"
                                    tint: emojiPicker.visible ? t.accent : t.text2
                                    onClicked: emojiPicker.toggle(false, "")
                                }
                                IconButton {
                                    id: musicBtn
                                    anchors.right: attachBtn.left
                                    anchors.bottom: parent.bottom
                                    anchors.bottomMargin: 4
                                    iconName: "music"; tip: "MusicDiary badge (/music)"
                                    tint: musicDialog.visible ? t.accent : t.text2
                                    onClicked: musicDialog.openWith("")
                                }
                                IconButton {
                                    id: attachBtn
                                    anchors.right: parent.right
                                    anchors.rightMargin: 4
                                    anchors.bottom: parent.bottom
                                    anchors.bottomMargin: 4
                                    iconName: "clip"; tip: "Attach files (or drop / paste them)"
                                    onClicked: root.pickFiles()
                                }

                                ScrollView {
                                    anchors.left: emojiBtn.right
                                    anchors.right: musicBtn.left
                                    anchors.top: parent.top
                                    anchors.bottom: parent.bottom
                                    TextArea {
                                        id: composer
                                        placeholderText: !root.loggedIn ? "Not connected"
                                                         : root.attachments.length > 0 ? "Add a caption…" : "Message"
                                        placeholderTextColor: t.text3
                                        color: t.text
                                        selectionColor: t.accent
                                        selectedTextColor: t.accentFg
                                        wrapMode: TextArea.Wrap
                                        font.pixelSize: 15
                                        background: null
                                        topPadding: 12
                                        bottomPadding: 12
                                        leftPadding: 4
                                        rightPadding: 4
                                        selectByMouse: true

                                        // :shortcode and /command completion
                                        property string token: ""
                                        property var slashMatches: []
                                        property bool slashDismissed: false
                                        readonly property var slashCommands: [
                                            { cmd: "/image", args: "[prompt]", desc: "Generate an image with AI", icon: "sparkles", hasArgs: true, aliases: [] },
                                            { cmd: "/music", args: "[kind] [period]", desc: "Send a MusicDiary badge", icon: "music", hasArgs: true, aliases: ["musicdiary", "md"] },
                                            { cmd: "/np",    args: "", desc: "Send now playing from Melody", icon: "music", hasArgs: false, aliases: ["nowplaying"] }
                                        ]
                                        function updateSlash() {
                                            if (slashDismissed || root.editId !== "" || root.attachments.length > 0) {
                                                slashMatches = []
                                                return
                                            }
                                            var m = text.match(/^\/([a-z]*)$/i)
                                            if (!m || cursorPosition !== text.length) {
                                                slashMatches = []
                                                return
                                            }
                                            var q = m[1].toLowerCase()
                                            var exact = [], loose = []
                                            for (var i = 0; i < slashCommands.length; i++) {
                                                var c = slashCommands[i]
                                                var name = c.cmd.substring(1)
                                                var hit = q === "" || name.indexOf(q) === 0
                                                if (!hit) {
                                                    for (var j = 0; j < c.aliases.length; j++) {
                                                        if (c.aliases[j].indexOf(q) === 0) { hit = true; break }
                                                    }
                                                }
                                                if (hit) exact.push(c)
                                                else if (c.desc.toLowerCase().indexOf(q) >= 0) loose.push(c)
                                            }
                                            slashMatches = exact.concat(loose)
                                            slashList.currentIndex = 0
                                        }
                                        function acceptSlash(i, run) {
                                            var item = slashMatches[i]
                                            if (!item) return
                                            slashDismissed = true
                                            slashMatches = []
                                            if (run) {
                                                text = item.cmd
                                                root.send()
                                            } else {
                                                text = item.cmd + (item.hasArgs ? " " : "")
                                                cursorPosition = text.length
                                            }
                                        }
                                        onTextChanged: {
                                            draftTimer.restart()
                                            if (text !== "" && !text.startsWith("/") && root.editId === "") root.call("typing")
                                            linkTimer.restart()
                                            slashDismissed = false
                                            updateSlash()
                                            if (slashMatches.length > 0) {
                                                if (token !== "") { token = ""; root.call("complete", "") }
                                                return
                                            }
                                            var before = text.substring(0, cursorPosition)
                                            var full = before.match(/(^|\s):([a-z0-9_+\-]+):$/i)
                                            if (full) {
                                                root.call("exact", full[2])
                                                if (root.exactEmoji !== "") {
                                                    var e = root.exactEmoji
                                                    var start = cursorPosition - full[2].length - 2
                                                    token = ""
                                                    root.call("complete", "")
                                                    remove(start, cursorPosition)
                                                    insert(start, e)
                                                    root.call("emojiUse", e)
                                                    return
                                                }
                                            }
                                            var m = before.match(/(^|\s):([a-z0-9_+\-]{2,})$/i)
                                            token = m ? m[2] : ""
                                            root.call("complete", token)
                                            completion.currentIndex = 0
                                        }
                                        function acceptCompletion(i) {
                                            var e = completionModel.data(completionModel.index(i, 0), 257)
                                            var start = cursorPosition - token.length - 1
                                            token = ""
                                            root.call("complete", "")
                                            remove(start, cursorPosition)
                                            insert(start, e)
                                            root.call("emojiUse", e)
                                        }
                                        readonly property bool completing: token !== "" && completion.count > 0
                                        readonly property bool slashCompleting: !slashDismissed && slashMatches.length > 0 && root.editId === "" && root.attachments.length === 0

                                        Keys.onPressed: (event) => {
                                            if (slashCompleting) {
                                                if (event.key === Qt.Key_Down) { slashList.currentIndex = (slashList.currentIndex + 1) % slashList.count; event.accepted = true; return }
                                                if (event.key === Qt.Key_Up) { slashList.currentIndex = (slashList.currentIndex - 1 + slashList.count) % slashList.count; event.accepted = true; return }
                                                if (event.key === Qt.Key_Tab) { acceptSlash(slashList.currentIndex, false); event.accepted = true; return }
                                                if ((event.key === Qt.Key_Return || event.key === Qt.Key_Enter) && !(event.modifiers & Qt.ShiftModifier)) {
                                                    acceptSlash(slashList.currentIndex, true); event.accepted = true; return
                                                }
                                                if (event.key === Qt.Key_Escape) { slashDismissed = true; slashMatches = []; event.accepted = true; return }
                                            }
                                            if (completing) {
                                                if (event.key === Qt.Key_Down) { completion.currentIndex = Math.min(completion.count - 1, completion.currentIndex + 1); event.accepted = true; return }
                                                if (event.key === Qt.Key_Up) { completion.currentIndex = Math.max(0, completion.currentIndex - 1); event.accepted = true; return }
                                                if (event.key === Qt.Key_Tab || event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
                                                    acceptCompletion(completion.currentIndex); event.accepted = true; return
                                                }
                                                if (event.key === Qt.Key_Escape) { token = ""; root.call("complete", ""); event.accepted = true; return }
                                            }
                                            if ((event.key === Qt.Key_Return || event.key === Qt.Key_Enter) && !(event.modifiers & Qt.ShiftModifier)) {
                                                root.send(); event.accepted = true; return
                                            }
                                            if (event.key === Qt.Key_Escape) {
                                                if (emojiPicker.visible) emojiPicker.close()
                                                else if (root.replyId !== "" || root.editId !== "") root.cancelCompose()
                                                else root.attachments = []
                                                event.accepted = true; return
                                            }
                                            if (event.key === Qt.Key_Up && text === "" && root.attachments.length === 0) {
                                                event.accepted = root.editLastOwn(); return
                                            }
                                            if (event.matches(StandardKey.Paste) && root.pasteAttachments()) {
                                                event.accepted = true; return
                                            }
                                        }
                                    }
                                }

                                // /command completion popup
                                Rectangle {
                                    visible: composer.slashCompleting
                                    anchors.bottom: parent.top
                                    anchors.bottomMargin: 8
                                    x: 40
                                    width: Math.min(400, parent.width - 48)
                                    height: slashList.count * 52 + 10
                                    radius: 12
                                    color: t.raised
                                    border.width: 1
                                    border.color: t.line
                                    ListView {
                                        id: slashList
                                        anchors.fill: parent
                                        anchors.margins: 5
                                        model: composer.slashMatches
                                        interactive: false
                                        delegate: Rectangle {
                                            id: sRow
                                            required property int index
                                            required property var modelData
                                            width: ListView.view.width
                                            height: 52
                                            radius: 8
                                            readonly property bool current: index === slashList.currentIndex
                                            color: current ? t.accentSoft : (sHover.hovered ? t.raisedHover : "transparent")
                                            HoverHandler { id: sHover; cursorShape: Qt.PointingHandCursor }
                                            Rectangle {
                                                visible: sRow.current
                                                width: 3; height: 24; radius: 1.5
                                                anchors.verticalCenter: parent.verticalCenter
                                                color: t.accent
                                            }
                                            Rectangle {
                                                id: sIcon
                                                x: 12; anchors.verticalCenter: parent.verticalCenter
                                                width: 32; height: 32; radius: 8
                                                color: sRow.current ? t.accent : t.field
                                                Icon { anchors.centerIn: parent; name: sRow.modelData.icon; size: 16; tint: sRow.current ? t.accentFg : t.text2 }
                                            }
                                            Column {
                                                anchors.left: sIcon.right; anchors.leftMargin: 10
                                                anchors.right: sHint.visible ? sHint.left : parent.right
                                                anchors.rightMargin: 8
                                                anchors.verticalCenter: parent.verticalCenter
                                                spacing: 1
                                                Row {
                                                    spacing: 6
                                                    Text {
                                                        text: sRow.modelData.cmd
                                                        color: sRow.current ? t.accent : t.text
                                                        font.family: "JetBrains Mono, Fira Code, DejaVu Sans Mono, monospace"
                                                        font.pixelSize: 13
                                                        font.weight: Font.DemiBold
                                                    }
                                                    Text {
                                                        visible: sRow.modelData.args !== ""
                                                        text: sRow.modelData.args
                                                        color: t.text3
                                                        font.family: "JetBrains Mono, Fira Code, DejaVu Sans Mono, monospace"
                                                        font.pixelSize: 12
                                                    }
                                                }
                                                Text {
                                                    width: parent.width
                                                    text: sRow.modelData.desc
                                                    color: t.text2
                                                    font.pixelSize: 12
                                                    elide: Text.ElideRight
                                                }
                                            }
                                            Text {
                                                id: sHint
                                                visible: sRow.current
                                                anchors.right: parent.right
                                                anchors.rightMargin: 10
                                                anchors.verticalCenter: parent.verticalCenter
                                                text: "Tab ↹ · ↵"
                                                color: t.accent
                                                font.pixelSize: 11
                                                opacity: 0.85
                                            }
                                            TapHandler { onTapped: composer.acceptSlash(sRow.index, true) }
                                        }
                                    }
                                }

                                // :shortcode completion popup
                                Rectangle {
                                    visible: composer.completing
                                    anchors.bottom: parent.top
                                    anchors.bottomMargin: 8
                                    x: 40
                                    width: 320
                                    height: Math.min(completion.count, 8) * 36 + 10
                                    radius: 12
                                    color: t.raised
                                    border.width: 1
                                    border.color: t.line
                                    ListView {
                                        id: completion
                                        anchors.fill: parent
                                        anchors.margins: 5
                                        model: completionModel
                                        interactive: false
                                        delegate: Rectangle {
                                            required property int index
                                            required property string e
                                            required property string code
                                            width: ListView.view.width
                                            height: 36
                                            radius: 8
                                            readonly property bool current: index === completion.currentIndex
                                            color: current ? t.accentSoft : (cHover.hovered ? t.raisedHover : "transparent")
                                            HoverHandler { id: cHover }
                                            Rectangle {
                                                visible: parent.current
                                                width: 3; height: 18; radius: 1.5
                                                anchors.verticalCenter: parent.verticalCenter
                                                color: t.accent
                                            }
                                            Row {
                                                anchors.verticalCenter: parent.verticalCenter
                                                x: 12
                                                spacing: 12
                                                Text { text: e; font.pixelSize: 20; anchors.verticalCenter: parent.verticalCenter }
                                                Text {
                                                    text: ":" + code + ":"
                                                    color: parent.parent.current ? t.accent : t.text
                                                    font.pixelSize: 14
                                                    font.weight: parent.parent.current ? Font.DemiBold : Font.Normal
                                                    anchors.verticalCenter: parent.verticalCenter
                                                }
                                            }
                                            Text {
                                                visible: parent.current
                                                anchors.right: parent.right
                                                anchors.rightMargin: 10
                                                anchors.verticalCenter: parent.verticalCenter
                                                text: "Tab ↹"
                                                color: t.accent
                                                font.pixelSize: 11
                                                opacity: 0.8
                                            }
                                            TapHandler { onTapped: composer.acceptCompletion(index) }
                                        }
                                    }
                                }
                            }

                            AbstractButton {
                                id: sendBtn
                                Layout.alignment: Qt.AlignBottom
                                Layout.preferredWidth: 46
                                Layout.preferredHeight: 46
                                enabled: composer.text.trim() !== "" || root.attachments.length > 0
                                hoverEnabled: true
                                focusPolicy: Qt.NoFocus
                                onClicked: root.send()
                                background: Rectangle {
                                    radius: 23
                                    color: !sendBtn.enabled ? t.field : (sendBtn.hovered ? Qt.lighter(t.accent, 1.1) : t.accent)
                                    Behavior on color { ColorAnimation { duration: 120 } }
                                }
                                contentItem: Item {
                                    Icon {
                                        anchors.centerIn: parent
                                        anchors.horizontalCenterOffset: root.editId !== "" ? 0 : 1
                                        name: root.editId !== "" ? "check" : "send"
                                        size: 20
                                        tint: sendBtn.enabled ? t.accentFg : t.text3
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    
        // ------------------------------------------------ contact / group info
        Rectangle {
            Layout.fillHeight: true
            Layout.preferredWidth: 1
            visible: root.infoOpen
            color: t.line
        }
        Rectangle {
            id: infoPanel
            Layout.fillHeight: true
            Layout.preferredWidth: 340
            visible: root.infoOpen
            color: t.panel

            RowLayout {
                id: infoHeader
                anchors.left: parent.left
                anchors.right: parent.right
                height: 64
                anchors.leftMargin: 10
                anchors.rightMargin: 16
                spacing: 6
                IconButton { iconName: "x"; tip: "Close"; onClicked: root.infoOpen = false }
                Text {
                    Layout.fillWidth: true
                    text: root.currentJid.startsWith("group:") ? "Group info" : "Contact info"
                    color: t.text; font.pixelSize: 16; font.weight: Font.DemiBold
                }
            }
            Rectangle { anchors.top: infoHeader.bottom; width: parent.width; height: 1; color: t.line }

            Flickable {
                id: infoFlick
                WheelScroll { flick: infoFlick }
                anchors.top: infoHeader.bottom
                anchors.topMargin: 1
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.bottom: parent.bottom
                clip: true
                contentHeight: infoCol.implicitHeight + 24
                boundsBehavior: Flickable.StopAtBounds
                ScrollBar.vertical: ScrollBar {}

                Column {
                    id: infoCol
                    width: parent.width
                    spacing: 0

                    // identity
                    Column {
                        width: parent.width
                        topPadding: 28
                        bottomPadding: 22
                        spacing: 6
                        Avatar {
                            anchors.horizontalCenter: parent.horizontalCenter
                            width: 140; height: 140
                            source: root.infoAvatar
                            initials: root.infoInitials
                            tint: root.infoColor
                            TapHandler {
                                enabled: root.infoAvatar !== ""
                                onTapped: viewer.show("avatar:" + root.currentJid, "image", root.infoAvatar, "Profile photo")
                            }
                            HoverHandler { enabled: root.infoAvatar !== ""; cursorShape: Qt.PointingHandCursor }
                        }
                        Item { width: 1; height: 10 }
                        Text {
                            width: parent.width - 40
                            anchors.horizontalCenter: parent.horizontalCenter
                            horizontalAlignment: Text.AlignHCenter
                            text: root.infoName
                            color: t.text; font.pixelSize: 20; font.weight: Font.DemiBold
                            wrapMode: Text.Wrap
                        }
                        Text {
                            anchors.horizontalCenter: parent.horizontalCenter
                            text: root.infoSub
                            color: t.text2; font.pixelSize: 14
                            visible: text !== ""
                            TapHandler { onTapped: { root.call("copy", root.infoSub); root.statusText = "Copied " + root.infoSub } }
                            HoverHandler { cursorShape: Qt.PointingHandCursor }
                        }
                    }

                    // quick actions
                    Row {
                        anchors.horizontalCenter: parent.horizontalCenter
                        spacing: 10
                        bottomPadding: 18
                        Repeater {
                            model: [
                                { icon: "mute", label: root.currentMuted ? "Unmute" : "Mute", act: "mute" },
                                { icon: "pin", label: root.currentPinned ? "Unpin" : "Pin", act: "pin" },
                                { icon: "archive", label: root.currentArchived ? "Unarchive" : "Archive", act: "archive" }
                            ]
                            delegate: AbstractButton {
                                id: qa
                                required property var modelData
                                width: 92; height: 64
                                hoverEnabled: true
                                background: Rectangle { radius: 12; color: qa.hovered ? t.selected : t.field }
                                contentItem: Column {
                                    spacing: 6
                                    topPadding: 10
                                    Icon { anchors.horizontalCenter: parent.horizontalCenter; name: qa.modelData.icon; size: 18; tint: t.accent }
                                    Text { anchors.horizontalCenter: parent.horizontalCenter; text: qa.modelData.label; color: t.text; font.pixelSize: 12 }
                                }
                                onClicked: {
                                    var j = root.currentJid
                                    if (qa.modelData.act === "mute") root.call("mute", j, root.currentMuted ? "0" : "-1")
                                    else if (qa.modelData.act === "pin") root.call("pin", j, root.currentPinned ? "0" : "1")
                                    else root.call("archive", j, root.currentArchived ? "0" : "1")
                                }
                            }
                        }
                    }

                    component Section: Rectangle {
                        width: parent ? parent.width : 0
                        height: 8
                        color: t.bg
                    }

                    // about / description
                    Section { visible: aboutCol.visible }
                    Column {
                        id: aboutCol
                        visible: root.infoAbout !== "" || root.infoCreated !== ""
                        width: parent.width
                        padding: 20
                        spacing: 6
                        Text {
                            text: root.currentJid.startsWith("group:") ? "Description" : "About"
                            color: t.text3; font.pixelSize: 12; font.weight: Font.DemiBold
                            visible: root.infoAbout !== ""
                        }
                        TextEdit {
                            width: parent.width - 40
                            visible: root.infoAbout !== ""
                            text: root.infoAbout
                            color: t.text; font.pixelSize: 14
                            wrapMode: TextEdit.Wrap
                            readOnly: true
                            selectByMouse: true
                            selectionColor: t.accent
                        }
                        Text { text: root.infoCreated; color: t.text3; font.pixelSize: 12; visible: text !== ""; topPadding: 4 }
                    }

                    // details
                    Section { visible: detailCol.visible }
                    Column {
                        id: detailCol
                        readonly property var rows: JSON.parse(root.infoDetails)
                        visible: rows.length > 0
                        width: parent.width
                        padding: 20
                        spacing: 12
                        Repeater {
                            model: detailCol.rows
                            delegate: Column {
                                required property var modelData
                                width: detailCol.width - 40
                                spacing: 2
                                Text { text: modelData.label; color: t.text3; font.pixelSize: 12; font.weight: Font.DemiBold }
                                TextEdit {
                                    width: parent.width
                                    text: modelData.value
                                    color: t.text; font.pixelSize: 14
                                    wrapMode: TextEdit.Wrap
                                    readOnly: true
                                    selectByMouse: true
                                    selectionColor: t.accent
                                }
                            }
                        }
                    }

                    // shared media, files and links
                    Section { visible: historyCol.visible }
                    Column {
                        id: historyCol
                        visible: root.infoMediaTotal + root.infoFilesTotal + root.infoLinksTotal > 0
                        width: parent.width
                        padding: 20
                        topPadding: 10
                        spacing: 10

                        Row {
                            id: historyTabs
                            width: historyCol.width - 40
                            Repeater {
                                model: [
                                    { key: "media", label: "Media", n: root.infoMediaTotal },
                                    { key: "files", label: "Files", n: root.infoFilesTotal },
                                    { key: "links", label: "Links", n: root.infoLinksTotal }
                                ]
                                delegate: AbstractButton {
                                    id: tabBtn
                                    required property var modelData
                                    readonly property bool current: root.infoTabShown === modelData.key
                                    width: historyTabs.width / 3; height: 40
                                    enabled: modelData.n > 0
                                    hoverEnabled: true
                                    onClicked: root.infoTab = modelData.key
                                    background: Item {
                                        Rectangle { anchors.fill: parent; anchors.bottomMargin: 2; radius: 8; color: tabBtn.hovered && !tabBtn.current ? t.hover : "transparent" }
                                        Rectangle { anchors.bottom: parent.bottom; width: parent.width; height: 2; radius: 1; color: tabBtn.current ? t.accent : t.line }
                                    }
                                    contentItem: Text {
                                        text: tabBtn.modelData.label + (tabBtn.modelData.n > 0 ? "  " + tabBtn.modelData.n : "")
                                        color: tabBtn.current ? t.accent : (tabBtn.enabled ? t.text2 : t.text3)
                                        font.pixelSize: 13; font.weight: tabBtn.current ? Font.DemiBold : Font.Normal
                                        horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter
                                    }
                                }
                            }
                        }

                        GridView {
                            id: mediaGrid
                            visible: root.infoTabShown === "media"
                            width: historyCol.width - 40
                            height: visible ? Math.ceil(count / 3) * cellHeight : 0
                            interactive: false
                            model: mediaModel
                            cellWidth: Math.floor(width / 3)
                            cellHeight: cellWidth
                            delegate: Item {
                                required property string msgId
                                required property string media
                                required property string kind
                                width: mediaGrid.cellWidth
                                height: mediaGrid.cellHeight
                                Rectangle {
                                    anchors.fill: parent
                                    anchors.margins: 2
                                    radius: 4
                                    color: t.field
                                    visible: tileImg.status !== Image.Ready
                                    Icon { anchors.centerIn: parent; visible: kind !== "video"; name: "image"; size: 20; tint: t.text3 }
                                }
                                Image {
                                    id: tileImg
                                    anchors.fill: parent
                                    anchors.margins: 2
                                    source: media
                                    fillMode: Image.PreserveAspectCrop
                                    asynchronous: true
                                    sourceSize.width: 200
                                    smooth: true
                                }
                                Icon { visible: kind === "video"; anchors.centerIn: parent; name: "play"; size: 22; tint: tileImg.status === Image.Ready ? "white" : t.text3 }
                                TapHandler { onTapped: viewer.showGallery(msgId, kind === "video" ? "video" : "image", media) }
                                HoverHandler { cursorShape: Qt.PointingHandCursor }
                            }
                        }

                        ListView {
                            id: fileList
                            visible: root.infoTabShown === "files"
                            width: historyCol.width - 40
                            height: visible ? contentHeight : 0
                            interactive: false
                            model: fileModel
                            delegate: Item {
                                id: fileRow
                                required property string msgId
                                required property string name
                                required property string info
                                required property string time
                                width: ListView.view.width
                                height: 56
                                Rectangle { anchors.fill: parent; anchors.leftMargin: -8; anchors.rightMargin: -8; radius: 10; color: fileMa.containsMouse ? t.hover : "transparent" }
                                MouseArea {
                                    id: fileMa
                                    anchors.fill: parent
                                    hoverEnabled: true
                                    cursorShape: Qt.PointingHandCursor
                                    onClicked: root.call("openMedia", fileRow.msgId)
                                }
                                Rectangle {
                                    id: fileIconBox
                                    width: 38; height: 38; radius: 9
                                    anchors.verticalCenter: parent.verticalCenter
                                    color: t.accentSoft
                                    Icon { anchors.centerIn: parent; name: root.fileIcon(fileRow.name); size: 18; tint: t.accent }
                                }
                                Column {
                                    anchors.left: fileIconBox.right; anchors.leftMargin: 10
                                    anchors.right: fileSave.left; anchors.rightMargin: 4
                                    anchors.verticalCenter: parent.verticalCenter
                                    spacing: 1
                                    Text { width: parent.width; text: fileRow.name; color: t.text; font.pixelSize: 13; elide: Text.ElideMiddle; textFormat: Text.PlainText }
                                    Text { width: parent.width; text: [fileRow.info, fileRow.time].filter(function(x) { return x !== "" }).join(" · "); color: t.text3; font.pixelSize: 11; elide: Text.ElideRight }
                                }
                                IconButton {
                                    id: fileSave
                                    anchors.right: parent.right
                                    anchors.verticalCenter: parent.verticalCenter
                                    iconName: "download"; size: 32; iconSize: 16
                                    tip: root.portalOK ? "Save as…" : "Save to Downloads"
                                    onClicked: root.call("save", fileRow.msgId)
                                }
                            }
                        }

                        ListView {
                            id: linkList
                            visible: root.infoTabShown === "links"
                            width: historyCol.width - 40
                            height: visible ? contentHeight : 0
                            interactive: false
                            model: linkModel
                            delegate: Item {
                                id: linkRow
                                required property string url
                                required property string title
                                required property string site
                                required property string image
                                required property string time
                                width: ListView.view.width
                                height: 62
                                Rectangle { anchors.fill: parent; anchors.leftMargin: -8; anchors.rightMargin: -8; radius: 10; color: linkMa.containsMouse ? t.hover : "transparent" }
                                MouseArea {
                                    id: linkMa
                                    anchors.fill: parent
                                    hoverEnabled: true
                                    cursorShape: Qt.PointingHandCursor
                                    onClicked: root.call("link", linkRow.url)
                                    ToolTip.visible: containsMouse
                                    ToolTip.delay: 600
                                    ToolTip.text: linkRow.url
                                }
                                Rectangle {
                                    id: linkThumb
                                    width: 46; height: 46; radius: 8
                                    anchors.verticalCenter: parent.verticalCenter
                                    color: t.accentSoft
                                    clip: true
                                    Icon { anchors.centerIn: parent; visible: linkImg.status !== Image.Ready; name: "open"; size: 18; tint: t.accent }
                                    Image {
                                        id: linkImg
                                        anchors.fill: parent
                                        source: linkRow.image
                                        sourceSize.width: 92
                                        fillMode: Image.PreserveAspectCrop
                                        asynchronous: true
                                    }
                                }
                                Column {
                                    anchors.left: linkThumb.right; anchors.leftMargin: 10
                                    anchors.right: linkCopy.left; anchors.rightMargin: 4
                                    anchors.verticalCenter: parent.verticalCenter
                                    spacing: 1
                                    Text { width: parent.width; text: linkRow.title; color: t.text; font.pixelSize: 13; elide: Text.ElideRight; textFormat: Text.PlainText }
                                    Text { width: parent.width; text: [linkRow.site, linkRow.time].filter(function(x) { return x !== "" }).join(" · "); color: t.text3; font.pixelSize: 11; elide: Text.ElideRight; textFormat: Text.PlainText }
                                }
                                IconButton {
                                    id: linkCopy
                                    anchors.right: parent.right
                                    anchors.verticalCenter: parent.verticalCenter
                                    iconName: "copy"; size: 32; iconSize: 16; tip: "Copy link"
                                    onClicked: { root.call("copy", linkRow.url); root.statusText = "Link copied" }
                                }
                            }
                        }

                        AbstractButton {
                            id: moreBtn
                            readonly property int loaded: root.infoTabShown === "media" ? mediaGrid.count : root.infoTabShown === "files" ? fileList.count : linkList.count
                            readonly property int total: root.infoTabShown === "media" ? root.infoMediaTotal : root.infoTabShown === "files" ? root.infoFilesTotal : root.infoLinksTotal
                            visible: loaded < total
                            width: historyCol.width - 40; height: 36
                            hoverEnabled: true
                            onClicked: root.call("infoMore", root.infoTabShown)
                            background: Rectangle { radius: 18; color: moreBtn.hovered ? t.selected : t.field }
                            contentItem: Text {
                                text: "Show more (" + (moreBtn.total - moreBtn.loaded) + ")"
                                color: t.text; font.pixelSize: 13
                                horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter
                            }
                        }
                    }

                    // groups shared with this contact
                    Section { visible: commonList.count > 0 }
                    Column {
                        visible: commonList.count > 0
                        width: parent.width
                        topPadding: 16
                        bottomPadding: 8
                        Row {
                            leftPadding: 20
                            spacing: 8
                            bottomPadding: 6
                            Icon { name: "users"; size: 15; tint: t.text3; anchors.verticalCenter: parent.verticalCenter }
                            Text { text: commonList.count === 1 ? "1 group in common" : commonList.count + " groups in common"; color: t.text3; font.pixelSize: 12; font.weight: Font.DemiBold }
                        }
                        ListView {
                            id: commonList
                            width: parent.width
                            height: contentHeight
                            interactive: false
                            model: commonModel
                            delegate: Item {
                                id: cg
                                required property string jid
                                required property string name
                                required property string sub
                                required property string avatar
                                required property string initials
                                required property string tint
                                width: ListView.view.width
                                height: 58
                                Rectangle { anchors.fill: parent; anchors.leftMargin: 8; anchors.rightMargin: 8; radius: 10; color: cgMa.containsMouse ? t.hover : "transparent" }
                                Avatar {
                                    id: cgAv
                                    x: 20; anchors.verticalCenter: parent.verticalCenter
                                    width: 40; height: 40
                                    source: cg.avatar; initials: cg.initials; tint: cg.tint
                                }
                                Column {
                                    anchors.left: cgAv.right; anchors.leftMargin: 12
                                    anchors.right: parent.right; anchors.rightMargin: 20
                                    anchors.verticalCenter: parent.verticalCenter
                                    Text { width: parent.width; text: cg.name; color: t.text; font.pixelSize: 14; elide: Text.ElideRight }
                                    Text { width: parent.width; text: cg.sub; color: t.text3; font.pixelSize: 12; elide: Text.ElideRight }
                                }
                                MouseArea {
                                    id: cgMa
                                    anchors.fill: parent
                                    hoverEnabled: true
                                    cursorShape: Qt.PointingHandCursor
                                    onClicked: root.call("open", cg.jid)
                                }
                            }
                        }
                    }

                    // group members
                    Section { visible: memberList.count > 0 }
                    Column {
                        visible: memberList.count > 0
                        width: parent.width
                        topPadding: 16
                        Row {
                            leftPadding: 20
                            spacing: 8
                            bottomPadding: 6
                            Icon { name: "users"; size: 15; tint: t.text3; anchors.verticalCenter: parent.verticalCenter }
                            Text { text: memberList.count + " members"; color: t.text3; font.pixelSize: 12; font.weight: Font.DemiBold }
                        }
                        ListView {
                            id: memberList
                            width: parent.width
                            height: contentHeight
                            interactive: false
                            model: memberModel
                            delegate: Item {
                                id: mem
                                required property string jid
                                required property string name
                                required property string sub
                                required property string avatar
                                required property string initials
                                required property string tint
                                required property string role
                                width: ListView.view.width
                                height: 58
                                Rectangle { anchors.fill: parent; anchors.leftMargin: 8; anchors.rightMargin: 8; radius: 10; color: memMa.containsMouse ? t.hover : "transparent" }
                                Avatar {
                                    id: memAv
                                    x: 20; anchors.verticalCenter: parent.verticalCenter
                                    width: 40; height: 40
                                    source: mem.avatar; initials: mem.initials; tint: mem.tint
                                }
                                Column {
                                    anchors.left: memAv.right; anchors.leftMargin: 12
                                    anchors.right: roleTag.left; anchors.rightMargin: 8
                                    anchors.verticalCenter: parent.verticalCenter
                                    Text { width: parent.width; text: mem.name; color: t.text; font.pixelSize: 14; elide: Text.ElideRight }
                                    Text { width: parent.width; text: mem.sub; color: t.text3; font.pixelSize: 12; visible: text !== ""; elide: Text.ElideRight }
                                }
                                Rectangle {
                                    id: roleTag
                                    visible: mem.role !== ""
                                    anchors.right: parent.right; anchors.rightMargin: 20
                                    anchors.verticalCenter: parent.verticalCenter
                                    width: visible ? roleText.implicitWidth + 14 : 0; height: 20; radius: 10
                                    color: t.accentSoft
                                    Text { id: roleText; anchors.centerIn: parent; text: mem.role; color: t.accent; font.pixelSize: 11; font.weight: Font.DemiBold }
                                }
                                MouseArea {
                                    id: memMa
                                    anchors.fill: parent
                                    hoverEnabled: true
                                    cursorShape: Qt.PointingHandCursor
                                    onClicked: root.call("open", mem.jid)
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    // ================================================================ media viewer
    Popup {
        id: viewer
        parent: Overlay.overlay
        x: 0; y: 0
        width: root.width; height: root.height
        modal: true
        dim: false
        focus: true
        padding: 0
        closePolicy: Popup.CloseOnEscape
        property string msgId: ""
        property string kind: ""     // image | video
        property string thumb: ""
        property string src: ""
        property string name: ""
        property bool failed: false
        property real zoom: 1
        readonly property bool loading: src === "" && !failed
        readonly property int pos: indexOf(msgId)

        function show(id, k, th, n) {
            msgId = id; kind = k; thumb = th; name = n
            src = ""; failed = false; resetZoom()
            if (!opened) open()
            root.call("view", id)
        }
        // opened from the info panel: arrows walk the media history
        property bool gallery: false
        function galleryData(i, role) { return mediaModel.data(mediaModel.index(i, 0), role) } // 257 id, 258 media, 259 kind
        function galleryIndex() {
            for (var i = 0; i < mediaModel.rowCount(); i++)
                if (galleryData(i, 257) === msgId) return i
            return -1
        }
        function showGallery(id, k, th) { gallery = true; show(id, k, th, "") }
        function ready(s) {
            var i = s.indexOf("\n")
            if (s.substring(0, i) !== msgId) return
            src = s.substring(i + 1)
            failed = src === ""
        }
        function resetZoom() { zoom = 1; vimg.x = 0; vimg.y = 0 }
        function zoomBy(f) {
            zoom = Math.max(1, Math.min(8, zoom * f))
            if (zoom === 1) resetZoom()
        }
        // neighbours among the loaded messages (row 0 is the newest)
        function indexOf(id) {
            for (var i = 0; i < messageModel.rowCount(); i++)
                if (root.msgData(i, "msgId") === id) return i
            return -1
        }
        function step(dir) { // +1 = older, -1 = newer
            if (gallery) {
                var g = galleryIndex() + dir
                if (g < 0 || g >= mediaModel.rowCount() || galleryIndex() < 0) return
                var gid = galleryData(g, 257), gk = galleryData(g, 259), gm = galleryData(g, 258)
                if (dir > 0 && g >= mediaModel.rowCount() - 4 && mediaModel.rowCount() < root.infoMediaTotal)
                    root.call("infoMore", "media")
                show(gid, gk === "video" ? "video" : "image", gm, "")
                return
            }
            if (pos < 0) return
            for (var i = pos + dir; i >= 0 && i < messageModel.rowCount(); i += dir) {
                var vk = root.msgData(i, "viewKind")
                if (vk !== "" && !root.msgData(i, "deleted")) {
                    var doc = root.msgData(i, "kind") === "document"
                    show(root.msgData(i, "msgId"), vk, root.msgData(i, doc ? "preview" : "media"),
                         doc ? root.msgData(i, "plain").split("\n")[0].replace(/^📄 /, "") : "")
                    return
                }
            }
        }
        function hasStep(dir) {
            if (gallery) {
                var c = galleryIndex()
                return c >= 0 && c + dir >= 0 && c + dir < mediaModel.rowCount()
            }
            if (pos < 0) return false
            for (var i = pos + dir; i >= 0 && i < messageModel.rowCount(); i += dir)
                if (root.msgData(i, "viewKind") !== "" && !root.msgData(i, "deleted")) return true
            return false
        }
        onClosed: { vplayer.stop(); src = ""; msgId = ""; gallery = false; composer.forceActiveFocus() }

        background: Rectangle { color: Qt.rgba(0.03, 0.04, 0.05, 0.96) }

        contentItem: Item {
            focus: true
            Keys.onLeftPressed: viewer.step(1)
            Keys.onRightPressed: viewer.step(-1)
            Keys.onSpacePressed: if (viewer.kind === "video") vplayer.toggle()
            Keys.onPressed: (e) => {
                if (e.key === Qt.Key_Plus || e.key === Qt.Key_Equal) { viewer.zoomBy(1.25); e.accepted = true }
                else if (e.key === Qt.Key_Minus) { viewer.zoomBy(0.8); e.accepted = true }
                else if (e.key === Qt.Key_0) { viewer.resetZoom(); e.accepted = true }
                else if (e.key === Qt.Key_C && (e.modifiers & Qt.ControlModifier) && viewer.kind === "image") { root.call("copyImage", viewer.msgId); e.accepted = true }
            }

            // ---- picture
            Item {
                id: stage
                anchors.fill: parent
                anchors.topMargin: 60
                anchors.bottomMargin: viewer.kind === "video" ? 76 : 24
                anchors.leftMargin: 64
                anchors.rightMargin: 64
                clip: true
                Image {
                    id: vimg
                    width: stage.width; height: stage.height
                    visible: viewer.kind === "image" || vplayer.playbackState === MediaPlayer.StoppedState && viewer.src === ""
                    source: viewer.kind === "image" && viewer.src !== "" ? viewer.src : viewer.thumb
                    fillMode: Image.PreserveAspectFit
                    asynchronous: true
                    autoTransform: true
                    smooth: true
                    mipmap: true
                    scale: viewer.zoom
                    Behavior on scale { NumberAnimation { duration: 90 } }
                }
                DragHandler { target: vimg; enabled: viewer.kind === "image" && viewer.zoom > 1; cursorShape: Qt.ClosedHandCursor }
                WheelHandler {
                    enabled: viewer.kind === "image"
                    onWheel: (ev) => viewer.zoomBy(ev.angleDelta.y > 0 ? 1.15 : 1 / 1.15)
                }
                TapHandler {
                    onDoubleTapped: if (viewer.kind === "image") { if (viewer.zoom > 1) viewer.resetZoom(); else viewer.zoom = 2.5 }
                    onTapped: if (viewer.kind === "video") vplayer.toggle()
                }
                // ---- video
                VideoOutput {
                    id: vout
                    anchors.fill: parent
                    visible: viewer.kind === "video" && viewer.src !== ""
                }
                MediaPlayer {
                    id: vplayer
                    videoOutput: vout
                    audioOutput: AudioOutput { id: vaudio }
                    source: viewer.kind === "video" ? viewer.src : ""
                    onSourceChanged: if (source.toString() !== "") play()
                    function toggle() { if (playbackState === MediaPlayer.PlayingState) pause(); else play() }
                }
                // nothing to show yet: big spinner; a thumbnail is up: small one in the bar
                BusyIndicator { anchors.centerIn: parent; running: viewer.loading && vimg.status !== Image.Ready; visible: running }
                Text {
                    anchors.centerIn: parent
                    visible: viewer.failed
                    text: "Couldn't load this file"
                    color: "white"; font.pixelSize: 15
                }
            }

            // ---- top bar
            Rectangle {
                anchors.left: parent.left; anchors.right: parent.right
                height: 56
                color: Qt.rgba(0, 0, 0, 0.35)
                RowLayout {
                    anchors.fill: parent
                    anchors.leftMargin: 18; anchors.rightMargin: 10
                    spacing: 4
                    Column {
                        Layout.fillWidth: true
                        spacing: 1
                        Text {
                            width: parent.width
                            text: viewer.name !== "" ? viewer.name : (viewer.kind === "video" ? "Video" : "Photo")
                            color: "white"; font.pixelSize: 15; font.weight: Font.DemiBold
                            elide: Text.ElideMiddle
                        }
                        Text {
                            text: root.currentName + (viewer.pos >= 0 ? " · " + root.msgData(viewer.pos, "time") : "")
                            color: "#b8c0c8"; font.pixelSize: 12
                        }
                    }
                    BusyIndicator {
                        running: viewer.loading && vimg.status === Image.Ready
                        visible: running
                        Layout.preferredWidth: 28; Layout.preferredHeight: 28
                        ToolTip.visible: hovered; ToolTip.text: "Loading full resolution…"
                    }
                    Text {
                        visible: viewer.kind === "image" && viewer.zoom > 1
                        text: Math.round(viewer.zoom * 100) + "%"
                        color: "#b8c0c8"; font.pixelSize: 12
                        Layout.rightMargin: 6
                    }
                    IconButton { iconName: "zoomout"; tip: "Zoom out (−)"; tint: "white"; visible: viewer.kind === "image"; enabled: viewer.zoom > 1; opacity: enabled ? 1 : 0.4; onClicked: viewer.zoomBy(0.8) }
                    IconButton { iconName: "zoomin"; tip: "Zoom in (+)"; tint: "white"; visible: viewer.kind === "image"; onClicked: viewer.zoomBy(1.25) }
                    IconButton { iconName: "copy"; tip: "Copy image (Ctrl+C)"; tint: "white"; visible: viewer.kind === "image"; onClicked: root.call("copyImage", viewer.msgId) }
                    IconButton { iconName: "appwindow"; tip: "Open with…"; tint: "white"; onClicked: root.call("openWith", viewer.msgId) }
                    IconButton { iconName: "download"; tip: root.portalOK ? "Save as…" : "Save to Downloads"; tint: "white"; onClicked: root.call("save", viewer.msgId) }
                    IconButton { iconName: "x"; tip: "Close (Esc)"; tint: "white"; onClicked: viewer.close() }
                }
            }

            // ---- previous / next
            component NavButton: AbstractButton {
                id: nb
                property string iconName
                width: 44; height: 44
                anchors.verticalCenter: parent.verticalCenter
                hoverEnabled: true
                background: Rectangle { radius: 22; color: nb.hovered ? Qt.rgba(1, 1, 1, 0.22) : Qt.rgba(1, 1, 1, 0.1) }
                contentItem: Item { Icon { anchors.centerIn: parent; name: nb.iconName; size: 24; tint: "white" } }
            }
            NavButton { x: 10; iconName: "left"; visible: viewer.hasStep(1); onClicked: viewer.step(1) }
            NavButton { x: parent.width - width - 10; iconName: "right"; visible: viewer.hasStep(-1); onClicked: viewer.step(-1) }

            // ---- video controls
            Rectangle {
                visible: viewer.kind === "video"
                anchors.left: parent.left; anchors.right: parent.right; anchors.bottom: parent.bottom
                height: 64
                color: Qt.rgba(0, 0, 0, 0.35)
                RowLayout {
                    anchors.fill: parent
                    anchors.leftMargin: 14; anchors.rightMargin: 14
                    spacing: 10
                    IconButton {
                        iconName: vplayer.playbackState === MediaPlayer.PlayingState ? "pause" : "play"
                        tint: "white"; enabled: viewer.src !== ""
                        onClicked: vplayer.toggle()
                    }
                    Text { text: root.clock(vplayer.position); color: "white"; font.pixelSize: 12; font.features: { "tnum": 1 } }
                    Slider {
                        id: seek
                        Layout.fillWidth: true
                        from: 0; to: Math.max(1, vplayer.duration)
                        value: pressed ? value : vplayer.position
                        enabled: vplayer.seekable
                        onMoved: vplayer.position = value
                        background: Rectangle {
                            x: seek.leftPadding; y: seek.topPadding + seek.availableHeight / 2 - 2
                            width: seek.availableWidth; height: 4; radius: 2
                            color: Qt.rgba(1, 1, 1, 0.25)
                            Rectangle { width: seek.visualPosition * parent.width; height: 4; radius: 2; color: t.accent }
                        }
                        handle: Rectangle {
                            x: seek.leftPadding + seek.visualPosition * (seek.availableWidth - width)
                            y: seek.topPadding + seek.availableHeight / 2 - height / 2
                            width: 14; height: 14; radius: 7
                            color: "white"
                            visible: seek.hovered || seek.pressed
                        }
                        hoverEnabled: true
                    }
                    Text { text: root.clock(vplayer.duration); color: "#b8c0c8"; font.pixelSize: 12; font.features: { "tnum": 1 } }
                    IconButton {
                        iconName: vaudio.muted ? "volumeoff" : "volume"; tint: "white"
                        tip: vaudio.muted ? "Unmute" : "Mute"
                        onClicked: vaudio.muted = !vaudio.muted
                    }
                }
            }
        }
    }

    // ================================================================ menus & dialogs
    FileDialog {
        id: fileDialog
        title: "Send files"
        fileMode: FileDialog.OpenFiles
        onAccepted: root.addAttachments(selectedFiles)
    }

    ThemedMenu {
        id: msgMenu
        property var m: null
        function openFor(m) { msgMenu.m = m; popup() }
        readonly property bool hasMedia: m !== null && m.kind !== "" && !m.deleted
        readonly property bool own: m !== null && m.fromMe && !m.deleted

        // quick reactions
        MenuItem {
            implicitHeight: 48
            hoverEnabled: false
            background: Item {}
            contentItem: Row {
                spacing: 2
                Repeater {
                    model: ["👍", "❤️", "😂", "😮", "😢", "🙏"]
                    delegate: AbstractButton {
                        required property string modelData
                        width: 32; height: 40
                        hoverEnabled: true
                        background: Rectangle { radius: 10; color: parent.hovered ? t.raisedHover : "transparent" }
                        contentItem: Text { text: modelData; font.pixelSize: 22; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                        scale: hovered ? 1.15 : 1
                        Behavior on scale { NumberAnimation { duration: 90 } }
                        onClicked: { root.call("react", msgMenu.m.msgId, modelData); msgMenu.close() }
                    }
                }
                AbstractButton {
                    width: 32; height: 40
                    hoverEnabled: true
                    background: Rectangle { radius: 10; color: parent.hovered ? t.raisedHover : "transparent" }
                    contentItem: Item { Icon { anchors.centerIn: parent; name: "smile"; size: 19; tint: t.text2 } }
                    onClicked: { var id = msgMenu.m.msgId; msgMenu.close(); emojiPicker.toggle(true, id) }
                }
            }
        }
        MenuSeparator {
            contentItem: Rectangle { implicitHeight: 1; color: t.line }
        }
        MenuEntry {
            text: "Reply"; iconName: "reply"
            enabled: msgMenu.m !== null && !msgMenu.m.deleted
            onTriggered: root.replyTo(msgMenu.m)
        }
        MenuEntry {
            text: "Forward"; iconName: "forward"
            enabled: msgMenu.m !== null && !msgMenu.m.deleted
            onTriggered: forwardPicker.openFor(msgMenu.m.msgId)
        }
        MenuEntry {
            text: "Copy image"; iconName: "image"
            visible: msgMenu.m !== null && msgMenu.m.viewKind === "image" && !msgMenu.m.deleted
            onTriggered: root.call("copyImage", msgMenu.m.msgId)
        }
        MenuEntry {
            text: "Copy text"; iconName: "copy"
            visible: msgMenu.m !== null && msgMenu.m.plain !== ""
            onTriggered: root.call("copy", msgMenu.m.plain)
        }
        MenuEntry {
            text: "Edit"; iconName: "edit"
            visible: msgMenu.own && msgMenu.m.kind === ""
            onTriggered: root.startEdit(msgMenu.m.msgId, msgMenu.m.plain)
        }
        MenuEntry {
            text: "Open"; iconName: "open"
            visible: msgMenu.hasMedia
            onTriggered: msgMenu.m.activate()
        }
        MenuEntry {
            text: "Open with…"; iconName: "appwindow"
            visible: msgMenu.hasMedia
            onTriggered: root.call("openWith", msgMenu.m.msgId)
        }
        MenuEntry {
            text: root.portalOK ? "Save as…" : "Save to Downloads"; iconName: "download"
            visible: msgMenu.hasMedia
            onTriggered: root.call("save", msgMenu.m.msgId)
        }
        MenuEntry {
            text: "Delete for everyone"; iconName: "trash"; destructive: true
            visible: msgMenu.own
            onTriggered: { deleteDialog.msgId = msgMenu.m.msgId; deleteDialog.open() }
        }
    }

    Dialog {
        id: deleteDialog
        property string msgId: ""
        anchors.centerIn: Overlay.overlay
        modal: true
        padding: 22
        background: Rectangle { radius: 14; color: t.raised; border.width: 1; border.color: t.line }
        header: Text { text: "Delete message?"; color: t.text; font.pixelSize: 17; font.weight: Font.DemiBold; padding: 22; bottomPadding: 0 }
        contentItem: Text { text: "It will be deleted for everyone in this chat."; color: t.text2; font.pixelSize: 14 }
        footer: Row {
            layoutDirection: Qt.RightToLeft
            spacing: 8
            padding: 16
            AbstractButton {
                id: delOk
                implicitWidth: 100; implicitHeight: 36
                hoverEnabled: true
                background: Rectangle { radius: 18; color: delOk.hovered ? Qt.lighter(t.danger, 1.1) : t.danger }
                contentItem: Text { text: "Delete"; color: "white"; font.weight: Font.DemiBold; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                onClicked: { root.call("delete", deleteDialog.msgId); deleteDialog.close() }
            }
            AbstractButton {
                id: delCancel
                implicitWidth: 100; implicitHeight: 36
                hoverEnabled: true
                background: Rectangle { radius: 18; color: delCancel.hovered ? t.hover : t.field }
                contentItem: Text { text: "Cancel"; color: t.text; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                onClicked: deleteDialog.close()
            }
        }
    }

    ThemedMenu {
        id: chatMenu
        property string jid: ""
        property bool pinned: false
        property bool muted: false
        property bool archived: false
        property int unread: 0
        function openFor(jid, pinned, muted, archived, unread) {
            chatMenu.jid = jid; chatMenu.pinned = pinned; chatMenu.muted = muted
            chatMenu.archived = archived; chatMenu.unread = unread
            popup()
        }
        MenuEntry {
            text: "Mark as read"; iconName: "checks"
            visible: chatMenu.unread > 0
            onTriggered: root.call("markRead", chatMenu.jid)
        }
        MenuEntry {
            text: chatMenu.pinned ? "Unpin chat" : "Pin chat"; iconName: "pin"
            onTriggered: root.call("pin", chatMenu.jid, chatMenu.pinned ? "0" : "1")
        }
        MenuEntry {
            text: "Unmute"; iconName: "mute"
            visible: chatMenu.muted
            onTriggered: root.call("mute", chatMenu.jid, "0")
        }
        MenuEntry { text: "Mute for 8 hours"; iconName: "mute"; visible: !chatMenu.muted; onTriggered: root.call("mute", chatMenu.jid, "8") }
        MenuEntry { text: "Mute for 1 week"; iconName: "mute"; visible: !chatMenu.muted; onTriggered: root.call("mute", chatMenu.jid, "168") }
        MenuEntry { text: "Mute always"; iconName: "mute"; visible: !chatMenu.muted; onTriggered: root.call("mute", chatMenu.jid, "-1") }
        MenuEntry {
            text: "Encryption…"; iconName: "lock"
            onTriggered: { encryptMenu.jid = chatMenu.jid; encryptMenu.popup() }
        }
        MenuEntry {
            text: chatMenu.archived ? "Unarchive chat" : "Archive chat"; iconName: "archive"
            onTriggered: root.call("archive", chatMenu.jid, chatMenu.archived ? "0" : "1")
        }
        MenuEntry {
            text: "Delete chat"; iconName: "trash"; destructive: true
            onTriggered: { deleteChatDialog.jid = chatMenu.jid; deleteChatDialog.open() }
        }
    }

    ThemedMenu {
        id: encryptMenu
        property string jid: root.currentJid
        MenuEntry { text: "OMEMO encrypted"; iconName: "lock"; onTriggered: root.call("encrypt", encryptMenu.jid || root.currentJid, "1") }
        MenuEntry { text: "Plaintext (unencrypted)"; iconName: "unlock"; onTriggered: root.call("encrypt", encryptMenu.jid || root.currentJid, "0") }
    }

    Dialog {
        id: deleteChatDialog
        property string jid: ""
        anchors.centerIn: Overlay.overlay
        width: Math.min(420, root.width - 32)
        modal: true
        padding: 22
        background: Rectangle { radius: 14; color: t.raised; border.width: 1; border.color: t.line }
        header: Text { text: "Delete chat?"; color: t.text; font.pixelSize: 17; font.weight: Font.DemiBold; padding: 22; bottomPadding: 0 }
        contentItem: Text {
            wrapMode: Text.WordWrap
            text: "Its messages will be removed from Stanza on this device. The other person keeps their copy."
            color: t.text2
            font.pixelSize: 14
        }
        footer: Row {
            layoutDirection: Qt.RightToLeft
            spacing: 8
            padding: 16
            AbstractButton {
                id: delChatOk
                implicitWidth: 100; implicitHeight: 36
                hoverEnabled: true
                background: Rectangle { radius: 18; color: delChatOk.hovered ? Qt.lighter(t.danger, 1.1) : t.danger }
                contentItem: Text { text: "Delete"; color: "white"; font.weight: Font.DemiBold; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                onClicked: { root.call("deleteChat", deleteChatDialog.jid); deleteChatDialog.close() }
            }
            AbstractButton {
                id: delChatCancel
                implicitWidth: 100; implicitHeight: 36
                hoverEnabled: true
                background: Rectangle { radius: 18; color: delChatCancel.hovered ? t.hover : t.field }
                contentItem: Text { text: "Cancel"; color: t.text; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                onClicked: deleteChatDialog.close()
            }
        }
    }

    // ---- /image: pick a skill and provider, then the prompt
    Popup {
        id: imageDialog
        property var skills: []
        property string dir: ""
        property string skill: ""
        property var providers: []
        property string provider: ""
        function openWith(prompt) {
            imagePrompt.text = prompt
            root.call("imageSkills")
            open()
            imagePrompt.forceActiveFocus()
            imagePrompt.cursorPosition = imagePrompt.length
        }
        function load(json) {
            var d = JSON.parse(json)
            skills = d.skills || []
            dir = d.dir
            var ids = skills.map(function (s) { return s.id })
            if (ids.indexOf(skill) < 0) skill = ids.indexOf(d.skill) >= 0 ? d.skill : (ids.length > 0 ? ids[0] : "")
            providers = d.providers || []
            var pids = providers.map(function (p) { return p.id })
            if (pids.indexOf(provider) < 0) provider = pids.indexOf(d.provider) >= 0 ? d.provider : (pids.length > 0 ? pids[0] : "")
        }
        function skillName(id) {
            for (var i = 0; i < skills.length; i++) if (skills[i].id === id) return skills[i].name
            return id
        }
        function generate() {
            if (skill === "" || provider === "" || imagePrompt.text.trim() === "") return
            root.startGeneration(skill, skillName(skill), provider, imagePrompt.text)
            close()
        }
        Connections {
            target: root
            function onImageSkillsChanged() { if (root.imageSkills !== "") imageDialog.load(root.imageSkills) }
        }
        anchors.centerIn: Overlay.overlay
        width: Math.min(480, root.width - 32)
        modal: true
        padding: 0
        background: Rectangle { radius: 16; color: t.raised; border.width: 1; border.color: t.line }
        Overlay.modal: Rectangle { color: Qt.rgba(0, 0, 0, 0.5) }
        onClosed: if (!editor.opened) composer.forceActiveFocus()

        contentItem: ColumnLayout {
            spacing: 0
            RowLayout {
                Layout.fillWidth: true
                Layout.preferredHeight: 60
                Layout.leftMargin: 10
                Layout.rightMargin: 16
                IconButton { iconName: "x"; onClicked: imageDialog.close() }
                Text { Layout.fillWidth: true; text: "Generate image"; color: t.text; font.pixelSize: 16; font.weight: Font.DemiBold }
            }

            Text {
                Layout.fillWidth: true
                Layout.leftMargin: 20
                Layout.rightMargin: 20
                visible: imageDialog.skills.length === 0
                text: "No skills yet. Add a folder with a SKILL.md and reference images to " + imageDialog.dir + "."
                wrapMode: Text.WordWrap
                color: t.text2
                font.pixelSize: 14
                bottomPadding: 20
            }

            Text { visible: imageDialog.skills.length > 0; Layout.leftMargin: 20; text: "Skill"; color: t.text3; font.pixelSize: 12; font.weight: Font.Medium; bottomPadding: 6 }
            Flow {
                visible: imageDialog.skills.length > 0
                Layout.fillWidth: true
                Layout.leftMargin: 20
                Layout.rightMargin: 20
                spacing: 6
                Repeater {
                    model: imageDialog.skills
                    Chip {
                        required property var modelData
                        text: modelData.name
                        active: imageDialog.skill === modelData.id
                        onClicked: imageDialog.skill = modelData.id
                        ToolTip.visible: hovered && modelData.description !== ""
                        ToolTip.text: modelData.description
                        ToolTip.delay: 500
                    }
                }
            }

            Text { visible: imageDialog.skills.length > 0; Layout.leftMargin: 20; Layout.topMargin: 14; text: "Provider"; color: t.text3; font.pixelSize: 12; font.weight: Font.Medium; bottomPadding: 6 }
            Flow {
                visible: imageDialog.skills.length > 0
                Layout.fillWidth: true
                Layout.leftMargin: 20
                Layout.rightMargin: 20
                spacing: 6
                Repeater {
                    model: imageDialog.providers
                    Chip {
                        required property var modelData
                        text: modelData.label
                        active: imageDialog.provider === modelData.id
                        onClicked: imageDialog.provider = modelData.id
                    }
                }
            }
            Text {
                visible: imageDialog.skills.length > 0 && imageDialog.providers.length === 0
                Layout.fillWidth: true
                Layout.leftMargin: 20
                Layout.rightMargin: 20
                text: "Nothing to generate with: install the Codex or Antigravity CLI (uses your ChatGPT or Google plan), or set OPENAI_API_KEY / GEMINI_API_KEY."
                wrapMode: Text.WordWrap
                color: t.text2
                font.pixelSize: 13
            }

            Rectangle {
                visible: imageDialog.skills.length > 0
                Layout.fillWidth: true
                Layout.leftMargin: 20
                Layout.rightMargin: 20
                Layout.topMargin: 16
                Layout.preferredHeight: Math.min(160, Math.max(84, imagePrompt.implicitHeight))
                radius: 12
                color: t.dark ? t.bg : t.field
                border.width: imagePrompt.activeFocus ? 1 : 0
                border.color: t.accent
                ScrollView {
                    anchors.fill: parent
                    TextArea {
                        id: imagePrompt
                        placeholderText: "What should the image show?"
                        placeholderTextColor: t.text3
                        color: t.text
                        selectionColor: t.accent
                        selectedTextColor: t.accentFg
                        wrapMode: TextArea.Wrap
                        font.pixelSize: 14
                        background: null
                        padding: 12
                        selectByMouse: true
                        Keys.onReturnPressed: (e) => { if (e.modifiers & Qt.ShiftModifier) e.accepted = false; else imageDialog.generate() }
                        Keys.onEnterPressed: (e) => { if (e.modifiers & Qt.ShiftModifier) e.accepted = false; else imageDialog.generate() }
                    }
                }
            }

            RowLayout {
                visible: imageDialog.skills.length > 0
                Layout.fillWidth: true
                Layout.margins: 16
                Layout.leftMargin: 20
                spacing: 10
                Text {
                    Layout.fillWidth: true
                    text: root.gen !== null && root.gen.error === "" ? "Another image is still generating; this one replaces it." : ""
                    color: t.text3
                    font.pixelSize: 12
                    wrapMode: Text.WordWrap
                }
                AbstractButton {
                    id: genBtn
                    readonly property bool ready: imageDialog.skill !== "" && imageDialog.provider !== "" && imagePrompt.text.trim() !== ""
                    implicitWidth: 110; implicitHeight: 36
                    hoverEnabled: true
                    enabled: ready
                    background: Rectangle { radius: 18; color: genBtn.ready ? (genBtn.hovered ? Qt.lighter(t.accent, 1.1) : t.accent) : t.field }
                    contentItem: Text { text: "Generate"; color: genBtn.ready ? t.accentFg : t.text3; font.weight: Font.DemiBold; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                    onClicked: imageDialog.generate()
                }
            }
        }
    }

    // ---- /music: pick and send a live badge from a public musicdiary profile
    Popup {
        id: musicDialog
        property string baseUrl: "https://scrobble.mooned.de"
        property string user: ""
        property string kind: "now-playing"
        property string theme: "dark"
        property string accent: ""
        property bool borderOn: true
        property int badgeWidth: 440
        property int rowLimit: 5
        property string topType: "artists"
        property string period: "7d"
        property string pillMode: "now"
        property string collageGrid: "3x3"
        property bool titles: true
        property bool plays: false

        property bool editingProfile: false
        property bool loading: false
        property string localUrl: ""
        property string badgeUrl: ""
        property string error: ""

        readonly property var kinds: [
            {id: "now-playing", label: "Now playing"},
            {id: "recent",      label: "Recent"},
            {id: "top",         label: "Top charts"},
            {id: "stats",       label: "Stats"},
            {id: "pill",        label: "Pill"},
            {id: "collage",     label: "Collage"}
        ]
        readonly property var topTypes: [
            {id: "artists", label: "Artists"},
            {id: "albums",  label: "Albums"},
            {id: "tracks",  label: "Tracks"}
        ]
        readonly property var pillModes: [
            {id: "now",        label: "Now playing"},
            {id: "scrobbles",  label: "Scrobbles"},
            {id: "top-artist", label: "Top artist"},
            {id: "top-album",  label: "Top album"}
        ]
        readonly property var periods: [
            {id: "7d",    label: "7d"},
            {id: "30d",   label: "30d"},
            {id: "90d",   label: "90d"},
            {id: "365d",  label: "365d"},
            {id: "week",  label: "This week"},
            {id: "month", label: "This month"},
            {id: "year",  label: "This year"},
            {id: "all",   label: "All time"}
        ]
        readonly property var grids: [
            {id: "3x3", label: "3×3"},
            {id: "4x4", label: "4×4"},
            {id: "5x5", label: "5×5"},
            {id: "5x1", label: "5×1"},
            {id: "4x2", label: "4×2"}
        ]
        readonly property var themes: [
            {id: "dark",        label: "Dark"},
            {id: "light",       label: "Light"},
            {id: "transparent", label: "Transparent"}
        ]
        readonly property var accents: [
            {id: "",       color: "#ff6f4e", label: "Default"},
            {id: "4fd1b2", color: "#4fd1b2", label: "Mint"},
            {id: "6b9eff", color: "#6b9eff", label: "Blue"},
            {id: "c084fc", color: "#c084fc", label: "Violet"},
            {id: "f59e0b", color: "#f59e0b", label: "Amber"},
            {id: "ff4f7b", color: "#ff4f7b", label: "Rose"}
        ]
        readonly property var widths: [360, 440, 540, 640]
        readonly property var limits: [3, 5, 8, 10]

        readonly property bool isCollage: kind === "collage"
        readonly property bool isPill: kind === "pill"
        readonly property bool showPeriod: kind === "top" || kind === "stats" || isCollage || (isPill && pillMode !== "now")
        readonly property bool showLimit: kind === "recent" || kind === "top"
        readonly property bool canSend: localUrl !== "" && !loading && root.currentJid !== ""

        function openWith(args) {
            mdCaption.text = ""
            musicDialog.error = ""
            musicDialog.localUrl = ""
            musicDialog.badgeUrl = ""
            musicDialog.loading = false
            root.call("musicDiaryOpen", args || "")
            open()
        }
        function profileDisplay() {
            if (musicDialog.user === "") return musicDialog.baseUrl !== "https://scrobble.mooned.de" ? musicDialog.baseUrl : ""
            if (musicDialog.baseUrl !== "https://scrobble.mooned.de") return musicDialog.baseUrl + "/u/" + musicDialog.user
            return musicDialog.user
        }
        function loadState(json) {
            var d = JSON.parse(json)
            musicDialog.baseUrl = d.baseUrl || "https://scrobble.mooned.de"
            musicDialog.user = d.user || ""
            musicDialog.kind = d.kind || "now-playing"
            musicDialog.theme = d.theme || "dark"
            musicDialog.accent = d.accent || ""
            musicDialog.borderOn = d.border !== false
            musicDialog.badgeWidth = d.width || 440
            musicDialog.rowLimit = d.limit || 5
            musicDialog.topType = d.topType || "artists"
            musicDialog.period = d.period || "7d"
            musicDialog.pillMode = d.mode || "now"
            musicDialog.collageGrid = d.grid || "3x3"
            musicDialog.titles = d.titles !== false
            musicDialog.plays = !!d.plays
            musicDialog.editingProfile = musicDialog.user === ""
            mdProfileField.text = musicDialog.profileDisplay()
            if (musicDialog.editingProfile) {
                mdProfileField.forceActiveFocus()
                mdProfileField.cursorPosition = mdProfileField.length
            } else {
                mdCaption.forceActiveFocus()
            }
        }
        function loadPreview(json) {
            var p = JSON.parse(json)
            musicDialog.loading = !!p.loading
            musicDialog.badgeUrl = p.badgeUrl || ""
            musicDialog.error = p.error || ""
            if (p.localUrl) musicDialog.localUrl = p.localUrl
            else if (!musicDialog.loading && musicDialog.error !== "") musicDialog.localUrl = ""
        }
        function refresh() {
            if (musicDialog.user === "") return
            root.call("musicDiaryPreview", JSON.stringify({
                baseUrl: musicDialog.baseUrl,
                user: musicDialog.user,
                kind: musicDialog.kind,
                theme: musicDialog.theme,
                accent: musicDialog.accent,
                border: musicDialog.borderOn,
                width: musicDialog.badgeWidth,
                limit: musicDialog.rowLimit,
                topType: musicDialog.topType,
                period: musicDialog.period,
                mode: musicDialog.pillMode,
                grid: musicDialog.collageGrid,
                titles: musicDialog.titles,
                plays: musicDialog.plays
            }))
        }
        function saveProfile() {
            root.call("musicDiaryProfile", mdProfileField.text.trim())
        }
        function sendBadge() {
            if (!canSend) return
            var url = localUrl
            var cap = mdCaption.text.trim()
            var rep = root.replyId
            close()
            root.call("sendFile", url, cap, rep)
            root.cancelCompose()
            msgList.scrollToEnd()
        }
        function attachBadge() {
            if (localUrl === "" || loading) return
            var url = localUrl
            close()
            root.addAttachments([url])
        }

        Connections {
            target: root
            function onMusicDiaryStateChanged() { if (root.musicDiaryState !== "") musicDialog.loadState(root.musicDiaryState) }
            function onMusicDiaryPreviewChanged() { if (root.musicDiaryPreview !== "") musicDialog.loadPreview(root.musicDiaryPreview) }
        }

        anchors.centerIn: Overlay.overlay
        width: Math.min(540, root.width - 32)
        modal: true
        padding: 0
        background: Rectangle { radius: 16; color: t.raised; border.width: 1; border.color: t.line }
        Overlay.modal: Rectangle { color: Qt.rgba(0, 0, 0, 0.5) }
        onClosed: {
            root.call("musicDiaryCancel")
            if (!editor.opened && root.currentJid !== "") composer.forceActiveFocus()
        }

        contentItem: ColumnLayout {
            spacing: 0

            // header
            RowLayout {
                Layout.fillWidth: true
                Layout.preferredHeight: 58
                Layout.leftMargin: 10
                Layout.rightMargin: 14
                spacing: 6
                IconButton { iconName: "x"; onClicked: musicDialog.close() }
                Text { Layout.fillWidth: true; text: "MusicDiary badge"; color: t.text; font.pixelSize: 16; font.weight: Font.DemiBold }
                Chip {
                    text: musicDialog.user !== "" ? "@" + musicDialog.user : "Set profile"
                    active: musicDialog.editingProfile || musicDialog.user === ""
                    onClicked: {
                        musicDialog.editingProfile = !musicDialog.editingProfile
                        if (musicDialog.editingProfile) {
                            mdProfileField.text = musicDialog.profileDisplay()
                            mdProfileField.forceActiveFocus()
                            mdProfileField.selectAll()
                        }
                    }
                    ToolTip.visible: hovered
                    ToolTip.text: musicDialog.user !== "" ? musicDialog.baseUrl + "/u/" + musicDialog.user : "Set musicdiary username or profile URL"
                    ToolTip.delay: 500
                }
                IconButton {
                    visible: musicDialog.user !== ""
                    iconName: "reset"; tip: "Refresh badge"
                    enabled: !musicDialog.loading
                    opacity: enabled ? 1 : 0.45
                    onClicked: musicDialog.refresh()
                }
            }

            // profile setup / editor
            ColumnLayout {
                visible: musicDialog.editingProfile || musicDialog.user === ""
                Layout.fillWidth: true
                Layout.leftMargin: 20
                Layout.rightMargin: 20
                Layout.bottomMargin: 12
                spacing: 6
                RowLayout {
                    Layout.fillWidth: true
                    spacing: 8
                    Rectangle {
                        Layout.fillWidth: true
                        Layout.preferredHeight: 38
                        radius: 10
                        color: t.dark ? t.bg : t.field
                        border.width: mdProfileField.activeFocus ? 1.5 : 1
                        border.color: mdProfileField.activeFocus ? t.accent : t.line
                        TextField {
                            id: mdProfileField
                            anchors.fill: parent
                            placeholderText: "Username or profile URL (scrobble.mooned.de/u/name)"
                            placeholderTextColor: t.text3
                            color: t.text
                            selectionColor: t.accent
                            selectedTextColor: t.accentFg
                            font.pixelSize: 13
                            leftPadding: 12; rightPadding: 12
                            background: null
                            selectByMouse: true
                            onAccepted: musicDialog.saveProfile()
                        }
                    }
                    AbstractButton {
                        id: mdSaveBtn
                        implicitWidth: 74; implicitHeight: 38
                        hoverEnabled: true
                        enabled: mdProfileField.text.trim() !== ""
                        background: Rectangle {
                            radius: 10
                            color: mdSaveBtn.enabled ? (mdSaveBtn.hovered ? Qt.lighter(t.accent, 1.1) : t.accent) : t.field
                        }
                        contentItem: Text {
                            text: "Save"
                            color: mdSaveBtn.enabled ? t.accentFg : t.text3
                            font.pixelSize: 13; font.weight: Font.DemiBold
                            horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter
                        }
                        onClicked: musicDialog.saveProfile()
                    }
                }
                Text {
                    Layout.fillWidth: true
                    text: "Fetches public badges from " + musicDialog.baseUrl + " (enable Public profile in musicdiary Settings)."
                    color: t.text3
                    font.pixelSize: 12
                    wrapMode: Text.WordWrap
                }
            }

            // scrollable preview + options
            Flickable {
                id: mdScroll
                Layout.fillWidth: true
                Layout.preferredHeight: Math.min(mdBody.implicitHeight, Math.max(220, root.height - 230))
                contentWidth: width
                contentHeight: mdBody.implicitHeight
                clip: true
                boundsBehavior: Flickable.StopAtBounds
                ScrollBar.vertical: ScrollBar { policy: ScrollBar.AsNeeded }
                WheelScroll { flick: mdScroll }

                ColumnLayout {
                    id: mdBody
                    width: mdScroll.width
                    spacing: 0

                    // live preview
                    Rectangle {
                        Layout.fillWidth: true
                        Layout.leftMargin: 20
                        Layout.rightMargin: 20
                        Layout.preferredHeight: {
                            if (musicDialog.localUrl !== "" && mdPreviewImg.status === Image.Ready)
                                return Math.max(92, Math.min(260, Math.round(mdPreviewImg.implicitHeight * Math.min(1, (width - 28) / Math.max(1, mdPreviewImg.implicitWidth))) + 28))
                            return 116
                        }
                        radius: 12
                        color: t.dark ? t.bg : t.field
                        border.width: 1
                        border.color: t.line
                        clip: true

                        Image {
                            id: mdPreviewImg
                            anchors.fill: parent
                            anchors.margins: 12
                            source: musicDialog.localUrl
                            fillMode: Image.PreserveAspectFit
                            smooth: true
                            mipmap: true
                            cache: false
                            visible: musicDialog.localUrl !== "" && musicDialog.error === ""
                            opacity: musicDialog.loading ? 0.45 : 1
                            Behavior on opacity { NumberAnimation { duration: 120 } }
                        }

                        Text {
                            anchors.centerIn: parent
                            width: parent.width - 40
                            horizontalAlignment: Text.AlignHCenter
                            wrapMode: Text.WordWrap
                            font.pixelSize: 13
                            visible: musicDialog.error !== "" || (musicDialog.localUrl === "" && (musicDialog.loading || musicDialog.user === ""))
                            color: musicDialog.error !== "" ? t.danger : t.text3
                            text: musicDialog.error !== "" ? musicDialog.error
                                : musicDialog.loading ? "Loading badge…"
                                : "Set your musicdiary username above to preview badges."
                        }

                        Rectangle {
                            visible: musicDialog.loading && musicDialog.localUrl !== ""
                            anchors.top: parent.top; anchors.right: parent.right
                            anchors.margins: 8
                            radius: 10
                            color: Qt.rgba(0, 0, 0, 0.55)
                            implicitWidth: mdLoadLbl.implicitWidth + 16
                            implicitHeight: 22
                            Text {
                                id: mdLoadLbl
                                anchors.centerIn: parent
                                text: "Updating…"
                                color: "#ffffff"
                                font.pixelSize: 11
                            }
                        }

                        IconButton {
                            visible: musicDialog.badgeUrl !== ""
                            anchors.right: parent.right; anchors.bottom: parent.bottom
                            anchors.margins: 4
                            size: 30; iconSize: 15
                            iconName: "copy"; tip: "Copy badge URL"
                            onClicked: {
                                root.call("copy", musicDialog.badgeUrl)
                                root.statusText = "Badge URL copied"
                            }
                        }
                    }

                    // badge kind
                    Text { Layout.leftMargin: 20; Layout.topMargin: 14; text: "Badge"; color: t.text3; font.pixelSize: 12; font.weight: Font.Medium; bottomPadding: 6 }
                    Flow {
                        Layout.fillWidth: true
                        Layout.leftMargin: 20; Layout.rightMargin: 20
                        spacing: 6
                        Repeater {
                            model: musicDialog.kinds
                            Chip {
                                required property var modelData
                                text: modelData.label
                                active: musicDialog.kind === modelData.id
                                onClicked: {
                                    if (musicDialog.kind === modelData.id) return
                                    musicDialog.kind = modelData.id
                                    if (modelData.id === "stats" && musicDialog.period === "7d") musicDialog.period = "all"
                                    musicDialog.refresh()
                                }
                            }
                        }
                    }

                    // top chart type
                    Text { visible: musicDialog.kind === "top"; Layout.leftMargin: 20; Layout.topMargin: 12; text: "Chart"; color: t.text3; font.pixelSize: 12; font.weight: Font.Medium; bottomPadding: 6 }
                    Flow {
                        visible: musicDialog.kind === "top"
                        Layout.fillWidth: true
                        Layout.leftMargin: 20; Layout.rightMargin: 20
                        spacing: 6
                        Repeater {
                            model: musicDialog.topTypes
                            Chip {
                                required property var modelData
                                text: modelData.label
                                active: musicDialog.topType === modelData.id
                                onClicked: { musicDialog.topType = modelData.id; musicDialog.refresh() }
                            }
                        }
                    }

                    // pill content
                    Text { visible: musicDialog.isPill; Layout.leftMargin: 20; Layout.topMargin: 12; text: "Content"; color: t.text3; font.pixelSize: 12; font.weight: Font.Medium; bottomPadding: 6 }
                    Flow {
                        visible: musicDialog.isPill
                        Layout.fillWidth: true
                        Layout.leftMargin: 20; Layout.rightMargin: 20
                        spacing: 6
                        Repeater {
                            model: musicDialog.pillModes
                            Chip {
                                required property var modelData
                                text: modelData.label
                                active: musicDialog.pillMode === modelData.id
                                onClicked: {
                                    musicDialog.pillMode = modelData.id
                                    if (modelData.id === "scrobbles" && musicDialog.period === "7d") musicDialog.period = "all"
                                    musicDialog.refresh()
                                }
                            }
                        }
                    }

                    // collage grid & labels
                    Text { visible: musicDialog.isCollage; Layout.leftMargin: 20; Layout.topMargin: 12; text: "Grid"; color: t.text3; font.pixelSize: 12; font.weight: Font.Medium; bottomPadding: 6 }
                    Flow {
                        visible: musicDialog.isCollage
                        Layout.fillWidth: true
                        Layout.leftMargin: 20; Layout.rightMargin: 20
                        spacing: 6
                        Repeater {
                            model: musicDialog.grids
                            Chip {
                                required property var modelData
                                text: modelData.label
                                active: musicDialog.collageGrid === modelData.id
                                onClicked: { musicDialog.collageGrid = modelData.id; musicDialog.refresh() }
                            }
                        }
                        Chip {
                            text: "Titles"
                            active: musicDialog.titles
                            onClicked: { musicDialog.titles = !musicDialog.titles; musicDialog.refresh() }
                        }
                        Chip {
                            text: "Plays"
                            active: musicDialog.plays
                            onClicked: { musicDialog.plays = !musicDialog.plays; musicDialog.refresh() }
                        }
                    }

                    // period
                    Text { visible: musicDialog.showPeriod; Layout.leftMargin: 20; Layout.topMargin: 12; text: "Period"; color: t.text3; font.pixelSize: 12; font.weight: Font.Medium; bottomPadding: 6 }
                    Flow {
                        visible: musicDialog.showPeriod
                        Layout.fillWidth: true
                        Layout.leftMargin: 20; Layout.rightMargin: 20
                        spacing: 6
                        Repeater {
                            model: musicDialog.periods
                            Chip {
                                required property var modelData
                                text: modelData.label
                                active: musicDialog.period === modelData.id
                                onClicked: { musicDialog.period = modelData.id; musicDialog.refresh() }
                            }
                        }
                    }

                    // rows (recent / top)
                    Text { visible: musicDialog.showLimit; Layout.leftMargin: 20; Layout.topMargin: 12; text: "Rows"; color: t.text3; font.pixelSize: 12; font.weight: Font.Medium; bottomPadding: 6 }
                    Flow {
                        visible: musicDialog.showLimit
                        Layout.fillWidth: true
                        Layout.leftMargin: 20; Layout.rightMargin: 20
                        spacing: 6
                        Repeater {
                            model: musicDialog.limits
                            Chip {
                                required property var modelData
                                text: modelData + " items"
                                active: musicDialog.rowLimit === modelData
                                onClicked: { musicDialog.rowLimit = modelData; musicDialog.refresh() }
                            }
                        }
                    }

                    // theme, border & accent (non-collage)
                    Text { visible: !musicDialog.isCollage; Layout.leftMargin: 20; Layout.topMargin: 12; text: "Style"; color: t.text3; font.pixelSize: 12; font.weight: Font.Medium; bottomPadding: 6 }
                    Flow {
                        visible: !musicDialog.isCollage
                        Layout.fillWidth: true
                        Layout.leftMargin: 20; Layout.rightMargin: 20
                        spacing: 6
                        Repeater {
                            model: musicDialog.themes
                            Chip {
                                required property var modelData
                                text: modelData.label
                                active: musicDialog.theme === modelData.id
                                onClicked: { musicDialog.theme = modelData.id; musicDialog.refresh() }
                            }
                        }
                        Chip {
                            visible: !musicDialog.isPill
                            text: "Border"
                            active: musicDialog.borderOn
                            onClicked: { musicDialog.borderOn = !musicDialog.borderOn; musicDialog.refresh() }
                        }
                    }

                    // accent color swatches (non-collage)
                    RowLayout {
                        visible: !musicDialog.isCollage
                        Layout.fillWidth: true
                        Layout.leftMargin: 20; Layout.rightMargin: 20; Layout.topMargin: 10
                        spacing: 8
                        Text { text: "Accent"; color: t.text3; font.pixelSize: 12; font.weight: Font.Medium }
                        Repeater {
                            model: musicDialog.accents
                            AbstractButton {
                                id: mdSwatch
                                required property var modelData
                                readonly property bool selected: musicDialog.accent === modelData.id
                                implicitWidth: 24; implicitHeight: 24
                                hoverEnabled: true
                                focusPolicy: Qt.NoFocus
                                ToolTip.visible: hovered
                                ToolTip.text: modelData.label
                                ToolTip.delay: 400
                                background: Rectangle {
                                    radius: 12
                                    color: "transparent"
                                    border.width: mdSwatch.selected ? 2 : 0
                                    border.color: t.text
                                    Rectangle {
                                        anchors.centerIn: parent
                                        width: mdSwatch.selected ? 16 : 18
                                        height: width
                                        radius: width / 2
                                        color: modelData.color
                                    }
                                }
                                onClicked: { musicDialog.accent = modelData.id; musicDialog.refresh() }
                            }
                        }
                        Item { Layout.fillWidth: true }
                    }

                    // width (non-collage, non-pill)
                    RowLayout {
                        visible: !musicDialog.isCollage && !musicDialog.isPill
                        Layout.fillWidth: true
                        Layout.leftMargin: 20; Layout.rightMargin: 20; Layout.topMargin: 10
                        spacing: 6
                        Text { text: "Width"; color: t.text3; font.pixelSize: 12; font.weight: Font.Medium; Layout.rightMargin: 2 }
                        Repeater {
                            model: musicDialog.widths
                            Chip {
                                required property var modelData
                                text: modelData + "px"
                                active: musicDialog.badgeWidth === modelData
                                onClicked: { musicDialog.badgeWidth = modelData; musicDialog.refresh() }
                            }
                        }
                        Item { Layout.fillWidth: true }
                    }

                    Item { Layout.preferredHeight: 8 }
                }
            }

            // footer: caption + attach + send
            RowLayout {
                Layout.fillWidth: true
                Layout.margins: 16
                Layout.leftMargin: 20
                spacing: 8

                Rectangle {
                    Layout.fillWidth: true
                    Layout.preferredHeight: 36
                    radius: 18
                    color: t.dark ? t.bg : t.field
                    border.width: mdCaption.activeFocus ? 1.5 : 1
                    border.color: mdCaption.activeFocus ? t.accent : t.line
                    TextField {
                        id: mdCaption
                        anchors.fill: parent
                        placeholderText: "Add a caption…"
                        placeholderTextColor: t.text3
                        color: t.text
                        selectionColor: t.accent
                        selectedTextColor: t.accentFg
                        font.pixelSize: 14
                        leftPadding: 14; rightPadding: 14
                        background: null
                        selectByMouse: true
                        onAccepted: musicDialog.sendBadge()
                    }
                }

                AbstractButton {
                    id: mdAttachBtn
                    readonly property bool ready: musicDialog.localUrl !== "" && !musicDialog.loading
                    implicitWidth: 78; implicitHeight: 36
                    hoverEnabled: true
                    enabled: ready
                    ToolTip.visible: hovered && ready
                    ToolTip.text: "Attach to edit or send with other files"
                    ToolTip.delay: 500
                    background: Rectangle {
                        radius: 18
                        color: mdAttachBtn.ready ? (mdAttachBtn.hovered ? t.raisedHover : t.field) : t.field
                        border.width: 1; border.color: t.line
                    }
                    contentItem: Text {
                        text: "Attach"
                        color: mdAttachBtn.ready ? t.text : t.text3
                        font.pixelSize: 13; font.weight: Font.Medium
                        horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter
                    }
                    onClicked: musicDialog.attachBadge()
                }

                AbstractButton {
                    id: mdSendBtn
                    implicitWidth: 88; implicitHeight: 36
                    hoverEnabled: true
                    enabled: musicDialog.canSend
                    background: Rectangle {
                        radius: 18
                        color: musicDialog.canSend ? (mdSendBtn.hovered ? Qt.lighter(t.accent, 1.1) : t.accent) : t.field
                    }
                    contentItem: Text {
                        text: "Send"
                        color: musicDialog.canSend ? t.accentFg : t.text3
                        font.pixelSize: 14; font.weight: Font.DemiBold
                        horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter
                    }
                    onClicked: musicDialog.sendBadge()
                }
            }
        }
    }

    // ---- quick switcher (Ctrl+K): type a few letters, Enter opens the chat
    Popup {
        id: switcher
        parent: Overlay.overlay
        modal: true
        focus: true
        width: Math.min(560, root.width - 40)
        x: Math.round((root.width - width) / 2)
        y: Math.round(root.height * 0.14)
        padding: 0
        property int cur: 0
        readonly property var items: JSON.parse(root.switcherItems)
        onItemsChanged: { cur = 0; swList.positionViewAtBeginning() }
        onOpened: { swField.text = ""; root.call("switcher", ""); swField.forceActiveFocus() }
        onClosed: if (root.currentJid !== "") composer.forceActiveFocus()
        function pick(i) {
            var it = items[i]
            if (!it) return
            close()
            root.call(it.number ? "newChat" : "open", it.jid)
            if (search.text !== "") search.text = ""
        }
        function move(d) {
            if (items.length === 0) return
            cur = (cur + d + items.length) % items.length
            swList.positionViewAtIndex(cur, ListView.Contain)
        }
        Overlay.modal: Rectangle { color: Qt.rgba(0, 0, 0, t.dark ? 0.45 : 0.25) }
        background: Rectangle { radius: 14; color: t.raised; border.width: 1; border.color: t.line }

        contentItem: Column {
            Item {
                width: parent.width
                height: 54
                Icon { id: swIcon; x: 18; anchors.verticalCenter: parent.verticalCenter; name: "search"; size: 18; tint: t.text3 }
                TextField {
                    id: swField
                    anchors.left: swIcon.right; anchors.leftMargin: 6
                    anchors.right: parent.right; anchors.rightMargin: 14
                    anchors.verticalCenter: parent.verticalCenter
                    placeholderText: "Jump to a chat or contact"
                    placeholderTextColor: t.text3
                    color: t.text
                    selectionColor: t.accent
                    selectedTextColor: t.accentFg
                    font.pixelSize: 16
                    background: null
                    onTextChanged: root.call("switcher", text)
                    Keys.onUpPressed: switcher.move(-1)
                    Keys.onDownPressed: switcher.move(1)
                    Keys.onReturnPressed: switcher.pick(switcher.cur)
                    Keys.onEnterPressed: switcher.pick(switcher.cur)
                    Keys.onPressed: (e) => {
                        if (e.modifiers & Qt.ControlModifier && (e.key === Qt.Key_N || e.key === Qt.Key_J)) { switcher.move(1); e.accepted = true }
                        else if (e.modifiers & Qt.ControlModifier && e.key === Qt.Key_P) { switcher.move(-1); e.accepted = true }
                        else if (e.key === Qt.Key_Tab) { switcher.move(1); e.accepted = true }
                        else if (e.key === Qt.Key_Backtab) { switcher.move(-1); e.accepted = true }
                    }
                }
            }
            Rectangle { width: parent.width; height: 1; color: t.line }
            ListView {
                id: swList
                width: parent.width
                height: Math.min(count, 8) * 52 + (count > 0 ? 12 : 0)
                topMargin: 6; bottomMargin: 6; leftMargin: 6; rightMargin: 6
                clip: true
                interactive: count > 8
                boundsBehavior: Flickable.StopAtBounds
                model: switcher.items
                delegate: Rectangle {
                    id: swRow
                    required property var modelData
                    required property int index
                    width: ListView.view.width - 12
                    height: 52
                    radius: 9
                    color: index === switcher.cur ? t.selected : "transparent"
                    Avatar {
                        id: swAv
                        x: 10
                        width: 34; height: 34
                        anchors.verticalCenter: parent.verticalCenter
                        source: swRow.modelData.avatar
                        initials: swRow.modelData.initials
                        tint: swRow.modelData.tint
                    }
                    Column {
                        anchors.left: swAv.right; anchors.leftMargin: 12
                        anchors.right: swTag.left; anchors.rightMargin: 10
                        anchors.verticalCenter: parent.verticalCenter
                        spacing: 1
                        Text { width: parent.width; text: swRow.modelData.name; color: t.text; font.pixelSize: 14; font.weight: Font.DemiBold; elide: Text.ElideRight; textFormat: Text.PlainText }
                        Text { width: parent.width; text: swRow.modelData.sub; color: t.text3; font.pixelSize: 12; elide: Text.ElideRight; textFormat: Text.PlainText }
                    }
                    Row {
                        id: swTag
                        anchors.right: parent.right; anchors.rightMargin: 12
                        anchors.verticalCenter: parent.verticalCenter
                        spacing: 6
                        Text {
                            visible: swRow.modelData.contact || swRow.modelData.archived
                            text: swRow.modelData.contact ? "New chat" : "Archived"
                            color: t.text3; font.pixelSize: 12
                            anchors.verticalCenter: parent.verticalCenter
                        }
                        Rectangle {
                            visible: swRow.modelData.unread > 0
                            height: 18; width: Math.max(18, swBadge.implicitWidth + 10); radius: 9
                            color: t.accent
                            anchors.verticalCenter: parent.verticalCenter
                            Text { id: swBadge; anchors.centerIn: parent; text: swRow.modelData.unread; color: t.accentFg; font.pixelSize: 11; font.weight: Font.Bold }
                        }
                    }
                    HoverHandler { cursorShape: Qt.PointingHandCursor; onPointChanged: switcher.cur = swRow.index }
                    TapHandler { onTapped: switcher.pick(swRow.index) }
                }
            }
            Text {
                visible: swList.count === 0
                width: parent.width
                topPadding: 18; bottomPadding: 18
                horizontalAlignment: Text.AlignHCenter
                text: swField.text.trim() !== "" ? "No chats or contacts match" : "No chats yet"
                color: t.text3; font.pixelSize: 13
            }
            Rectangle { width: parent.width; height: 1; color: t.line }
            Text {
                width: parent.width
                topPadding: 9; bottomPadding: 10; leftPadding: 18
                text: "↑ ↓ to move   ·   Enter to open   ·   Esc to close"
                color: t.text3; font.pixelSize: 12
            }
        }
    }

    // ---- attachment editor: pictures maximized, with crop, pencil, arrow, text and blur.
    // Edits are kept as operations in image pixels; Go applies them to the
    // full-size picture when it is sent (editimage.go mirrors the drawing).
    FontMetrics { id: editFm; font.family: "Sans"; font.bold: true; font.pixelSize: 100 }
    Popup {
        id: editor
        parent: Overlay.overlay
        x: 0; y: 0
        width: root.width; height: root.height
        modal: true
        dim: false
        focus: true
        padding: 0
        closePolicy: Popup.NoAutoClose
        background: Rectangle { color: Qt.rgba(0.03, 0.04, 0.05, 0.97) }

        readonly property color ink: "#eef1f4"
        readonly property color ink2: "#9aa5b1"
        readonly property color chrome: Qt.rgba(1, 1, 1, 0.08)
        readonly property color chromeHover: Qt.rgba(1, 1, 1, 0.14)
        readonly property var swatches: ["#ff3b30", "#ffcc00", "#34c759", "#0a84ff", "#af52de", "#ffffff", "#000000"]

        property int cur: 0
        readonly property string url: cur >= 0 && cur < root.attachments.length ? root.attachments[cur] : ""
        readonly property string kind: url !== "" ? root.fileIcon(url) : ""
        readonly property bool isPicture: kind === "image" && base.status !== Image.Error
        readonly property bool editable: kind === "image" && !/\.(gif|svg)$/i.test(url) && base.status === Image.Ready
        property string tool: ""          // crop | pen | arrow | text | blur
        property color color: swatches[0]
        property int sizeIx: 1
        property var edits: ({})          // url -> {crop: [x,y,w,h] | null, ops: [...]}
        property var patches: ({})        // "url|x,y,w,h" -> blurred patch from Go
        property var undoStack: ({})
        property var redoStack: ({})
        property int rev: 0
        readonly property var ed: { rev; return edits[url] || ({crop: null, ops: []}) }
        readonly property real natW: base.implicitWidth
        readonly property real natH: base.implicitHeight
        readonly property real unit: Math.max(natW, natH) / 400
        readonly property real strokeW: unit * [1.2, 2.4, 4.8][sizeIx]
        readonly property real textS: unit * [7, 11, 17][sizeIx]
        readonly property real block: Math.max(4, Math.round(Math.max(natW, natH) / 40))
        property var cropLive: null       // crop rect while the crop tool is open
        readonly property var view: tool === "crop" || !ed.crop ? [0, 0, natW, natH] : ed.crop
        readonly property real s: natW > 0 && edStage.width > 0 ? Math.min(edStage.width / view[2], edStage.height / view[3], 2) : 1
        readonly property bool canUndo: { rev; return (undoStack[url] || []).length > 0 }
        readonly property bool canRedo: { rev; return (redoStack[url] || []).length > 0 }

        function openAt(i) {
            cur = i
            if (!opened) {
                tool = ""
                caption.text = composer.text
                open()
            }
            caption.forceActiveFocus()
        }
        function setTool(name) {
            commitText()
            tool = tool === name ? "" : name
            cropLive = tool === "crop" ? (ed.crop ? ed.crop.slice() : [0, 0, natW, natH]) : null
            stageFocus.forceActiveFocus()
        }
        function setColor(c) { color = c; if (textIn.visible) textIn.col = c.toString() }
        function setSize(i) { sizeIx = i; if (textIn.visible) textIn.size = textS }
        function mutate(f) {
            var before = JSON.stringify(ed)
            var u = undoStack[url] || []
            u.push(before)
            undoStack[url] = u
            redoStack[url] = []
            var e = JSON.parse(before)
            f(e)
            edits[url] = e
            rev++
        }
        function step(from, to) {
            commitText()
            var a = from[url]
            if (!a || a.length === 0) return
            var b = to[url] || []
            b.push(JSON.stringify(ed))
            to[url] = b
            edits[url] = JSON.parse(a.pop())
            if (tool === "crop") cropLive = ed.crop ? ed.crop.slice() : [0, 0, natW, natH]
            rev++
        }
        function undo() { step(undoStack, redoStack) }
        function redo() { step(redoStack, undoStack) }
        function select(i) { commitText(); cur = i; if (tool === "crop") cropLive = ed.crop ? ed.crop.slice() : [0, 0, natW, natH] }
        function remove(i) {
            commitText()
            var l = root.attachments.slice()
            l.splice(i, 1)
            if (cur >= l.length) cur = Math.max(0, l.length - 1)
            root.attachments = l
        }
        function discard() { textIn.visible = false; root.attachments = []; close() }
        function send() {
            commitText()
            for (var i = 0; i < root.attachments.length; i++) {
                var e = edits[root.attachments[i]]
                if (e && (e.crop || e.ops.length > 0)) root.call("setEdits", root.attachments[i], JSON.stringify(e))
            }
            composer.text = caption.text
            root.send()
            close()
        }
        onClosed: {
            edits = ({}); undoStack = ({}); redoStack = ({}); patches = ({}); rev++
            tool = ""; cropLive = null
            composer.forceActiveFocus()
        }

        // ---- drawing, shared by both canvases
        function arrowGeo(p, w) {
            var dx = p[2] - p[0], dy = p[3] - p[1]
            var l = Math.max(Math.hypot(dx, dy), 0.001)
            var ux = dx / l, uy = dy / l
            var hl = Math.min(w * 4.5, l * 0.6), hw = hl * 0.6
            var bx = p[2] - ux * hl, by = p[3] - uy * hl
            return {line: [p[0], p[1], p[2] - ux * hl * 0.8, p[3] - uy * hl * 0.8],
                    head: [p[2], p[3], bx - uy * hw, by + ux * hw, bx + uy * hw, by - ux * hw]}
        }
        function outlineFor(c) {
            var q = Qt.color(c)
            return 0.299 * q.r + 0.587 * q.g + 0.114 * q.b > 140 / 255 ? "rgba(0,0,0,0.55)" : "rgba(255,255,255,0.67)"
        }
        function textMetrics(size) {
            var px = Math.max(1, Math.round(size))
            return {px: px, ascent: editFm.ascent * px / 100, line: editFm.lineSpacing * px / 100}
        }
        function drawOp(ctx, op, dx, dy) {
            ctx.lineCap = "round"
            ctx.lineJoin = "round"
            if (op.t === "pen") {
                ctx.lineWidth = op.w
                ctx.strokeStyle = op.c
                ctx.beginPath()
                ctx.moveTo(op.p[0], op.p[1])
                if (op.p.length === 2) ctx.lineTo(op.p[0] + 0.01, op.p[1])
                for (var i = 2; i + 1 < op.p.length; i += 2) ctx.lineTo(op.p[i], op.p[i + 1])
                ctx.stroke()
            } else if (op.t === "arrow") {
                var g = arrowGeo(op.p, op.w)
                ctx.strokeStyle = op.c
                ctx.fillStyle = op.c
                ctx.lineWidth = op.w
                ctx.beginPath()
                ctx.moveTo(g.line[0], g.line[1])
                ctx.lineTo(g.line[2], g.line[3])
                ctx.stroke()
                ctx.lineWidth = op.w * 0.5
                ctx.beginPath()
                ctx.moveTo(g.head[0], g.head[1])
                ctx.lineTo(g.head[2], g.head[3])
                ctx.lineTo(g.head[4], g.head[5])
                ctx.closePath()
                ctx.stroke()
                ctx.fill()
            } else if (op.t === "text") {
                var m = textMetrics(op.s)
                var lines = op.text.split("\n")
                ctx.font = "bold " + m.px + "px Sans"
                ctx.lineWidth = op.s / 7
                ctx.strokeStyle = outlineFor(op.c)
                ctx.fillStyle = op.c
                var w = 0
                for (var j = 0; j < lines.length; j++) {
                    var x = op.p[0] + (dx || 0), y = op.p[1] + (dy || 0) + m.ascent + j * m.line
                    ctx.strokeText(lines[j], x, y)
                    ctx.fillText(lines[j], x, y)
                    w = Math.max(w, ctx.measureText(lines[j]).width)
                }
                return [op.p[0], op.p[1], w, lines.length * m.line]
            }
            return null
        }

        // ---- text tool
        function textHit(x, y) {
            var ops = ed.ops
            var pad = 6 / s
            for (var i = ops.length - 1; i >= 0; i--) {
                var b = drawn.bounds[i]
                if (ops[i].t === "text" && b && x >= b[0] - pad && x <= b[0] + b[2] + pad && y >= b[1] - pad && y <= b[1] + b[3] + pad)
                    return i
            }
            return -1
        }
        function startText(x, y, i) {
            if (i >= 0) {
                var op = ed.ops[i]
                textIn.index = i
                textIn.ix = op.p[0]; textIn.iy = op.p[1]
                textIn.size = op.s; textIn.col = op.c
                textIn.text = op.text
            } else {
                textIn.index = -1
                textIn.size = textS
                textIn.ix = x; textIn.iy = y - textMetrics(textS).line / 2
                textIn.col = color.toString()
                textIn.text = ""
            }
            drawn.skip = i
            textIn.visible = true
            textIn.forceActiveFocus()
            textIn.cursorPosition = textIn.length
        }
        function commitText() {
            if (!textIn.visible) return
            var txt = textIn.text.replace(/\s+$/, "")
            var i = textIn.index
            var op = {t: "text", c: textIn.col, s: textIn.size, p: [textIn.ix, textIn.iy], text: txt}
            textIn.visible = false
            drawn.skip = -1
            if (i >= 0) {
                var old = ed.ops[i]
                if (txt === "") mutate(function (e) { e.ops.splice(i, 1) })
                else if (old.text !== txt || old.c !== op.c || old.s !== op.s) mutate(function (e) { e.ops[i] = op })
                else drawn.requestPaint()
            } else if (txt !== "") {
                mutate(function (e) { e.ops.push(op) })
            }
            stageFocus.forceActiveFocus()
        }
        function cancelText() { textIn.visible = false; drawn.skip = -1; drawn.requestPaint(); stageFocus.forceActiveFocus() }

        Shortcut { sequences: [StandardKey.Undo]; enabled: editor.opened && !caption.activeFocus && !textIn.visible; onActivated: editor.undo() }
        Shortcut { sequences: [StandardKey.Redo, "Ctrl+Y"]; enabled: editor.opened && !caption.activeFocus && !textIn.visible; onActivated: editor.redo() }
        Shortcut { sequences: [StandardKey.Paste]; enabled: editor.opened && !caption.activeFocus && !textIn.visible; onActivated: root.pasteAttachments() }
        Shortcut {
            sequence: "Escape"
            enabled: editor.opened
            onActivated: {
                if (textIn.visible) editor.cancelText()
                else if (editor.tool !== "") editor.setTool(editor.tool)
                else editor.discard()
            }
        }

        // A blurred piece of the picture, rendered by Go with the same code
        // that blurs the picture when it is sent, so the preview is exact.
        component BlurPatch: Item {
            id: bp
            required property var modelData
            readonly property string key: editor.url + "|" + modelData.p.join(",")
            readonly property string patch: { editor.rev; return editor.patches[key] || "" }
            x: modelData.p[0] * editor.s
            y: modelData.p[1] * editor.s
            width: modelData.p[2] * editor.s
            height: modelData.p[3] * editor.s
            Component.onCompleted: if (patch === "") root.call("blurPreview", editor.url, modelData.p.join(","))
            Rectangle { anchors.fill: parent; visible: bpImg.status !== Image.Ready; color: Qt.rgba(0.5, 0.5, 0.5, 0.9) }
            Image { id: bpImg; anchors.fill: parent; source: bp.patch; smooth: true; cache: false }
        }

        component EdTool: AbstractButton {
            id: tb
            property string iconName: ""
            property bool active: false
            property string tip: ""
            implicitWidth: 40; implicitHeight: 40
            hoverEnabled: true
            focusPolicy: Qt.NoFocus
            opacity: enabled ? 1 : 0.35
            ToolTip.visible: tip !== "" && hovered
            ToolTip.text: tip
            ToolTip.delay: 500
            background: Rectangle {
                radius: 20
                color: tb.active ? t.accent : (tb.hovered ? editor.chromeHover : "transparent")
            }
            contentItem: Item { Icon { anchors.centerIn: parent; name: tb.iconName; size: 20; tint: tb.active ? "white" : editor.ink } }
        }

        contentItem: Item {
            FocusScope { id: stageFocus; focus: true }

            // ---- top bar
            Item {
                id: topBar
                anchors.left: parent.left; anchors.right: parent.right; anchors.top: parent.top
                height: 60
                Row {
                    anchors.left: parent.left; anchors.leftMargin: 12
                    anchors.verticalCenter: parent.verticalCenter
                    spacing: 10
                    EdTool { iconName: "x"; tip: "Discard"; onClicked: editor.discard() }
                    Text {
                        anchors.verticalCenter: parent.verticalCenter
                        text: "Send to " + root.currentName
                        color: editor.ink2; font.pixelSize: 14
                        textFormat: Text.PlainText
                        elide: Text.ElideRight
                        width: Math.min(implicitWidth, Math.max(0, topBar.width / 2 - tools.width / 2 - 80))
                    }
                }
                Row {
                    id: tools
                    anchors.centerIn: parent
                    spacing: 4
                    enabled: editor.editable
                    EdTool { iconName: "crop"; tip: "Crop"; active: editor.tool === "crop"; onClicked: editor.setTool("crop") }
                    EdTool { iconName: "pencil"; tip: "Draw"; active: editor.tool === "pen"; onClicked: editor.setTool("pen") }
                    EdTool { iconName: "arrow"; tip: "Arrow"; active: editor.tool === "arrow"; onClicked: editor.setTool("arrow") }
                    EdTool { iconName: "text"; tip: "Text"; active: editor.tool === "text"; onClicked: editor.setTool("text") }
                    EdTool { iconName: "blur"; tip: "Blur"; active: editor.tool === "blur"; onClicked: editor.setTool("blur") }
                }
                Row {
                    anchors.right: parent.right; anchors.rightMargin: 12
                    anchors.verticalCenter: parent.verticalCenter
                    spacing: 4
                    EdTool { iconName: "undo"; tip: "Undo (Ctrl+Z)"; enabled: editor.canUndo; onClicked: editor.undo() }
                    EdTool { iconName: "redo"; tip: "Redo (Ctrl+Shift+Z)"; enabled: editor.canRedo; onClicked: editor.redo() }
                }
            }

            // ---- tool options
            Item {
                id: optBar
                anchors.top: topBar.bottom
                anchors.left: parent.left; anchors.right: parent.right
                height: 40
                Row {
                    anchors.centerIn: parent
                    spacing: 6
                    visible: editor.tool === "pen" || editor.tool === "arrow" || editor.tool === "text"
                    Repeater {
                        model: editor.swatches
                        AbstractButton {
                            id: sw
                            required property string modelData
                            readonly property bool active: Qt.colorEqual(editor.color, modelData)
                            implicitWidth: 28; implicitHeight: 28
                            hoverEnabled: true
                            focusPolicy: Qt.NoFocus
                            anchors.verticalCenter: parent.verticalCenter
                            onClicked: editor.setColor(modelData)
                            background: Rectangle {
                                radius: 14
                                color: "transparent"
                                border.width: sw.active ? 2 : 0
                                border.color: editor.ink
                                Rectangle {
                                    anchors.centerIn: parent
                                    width: sw.active || sw.hovered ? 20 : 18; height: width; radius: width / 2
                                    color: sw.modelData
                                    border.width: 1
                                    border.color: Qt.rgba(1, 1, 1, 0.3)
                                }
                            }
                        }
                    }
                    Rectangle { width: 1; height: 22; color: editor.chromeHover; anchors.verticalCenter: parent.verticalCenter }
                    Repeater {
                        model: 3
                        AbstractButton {
                            id: sz
                            required property int index
                            implicitWidth: 30; implicitHeight: 30
                            hoverEnabled: true
                            focusPolicy: Qt.NoFocus
                            anchors.verticalCenter: parent.verticalCenter
                            onClicked: editor.setSize(index)
                            background: Rectangle {
                                radius: 15
                                color: editor.sizeIx === sz.index ? editor.chromeHover : (sz.hovered ? editor.chrome : "transparent")
                                Rectangle {
                                    anchors.centerIn: parent
                                    width: [6, 10, 16][sz.index]; height: width; radius: width / 2
                                    color: editor.ink
                                }
                            }
                        }
                    }
                }
                Row {
                    anchors.centerIn: parent
                    spacing: 8
                    visible: editor.tool === "crop"
                    Text { anchors.verticalCenter: parent.verticalCenter; text: "Drag the corners or edges"; color: editor.ink2; font.pixelSize: 13 }
                    AbstractButton {
                        id: cropReset
                        anchors.verticalCenter: parent.verticalCenter
                        implicitHeight: 30; implicitWidth: crText.implicitWidth + 28
                        hoverEnabled: true
                        focusPolicy: Qt.NoFocus
                        enabled: editor.ed.crop !== null
                        opacity: enabled ? 1 : 0.4
                        background: Rectangle { radius: 15; color: cropReset.hovered ? editor.chromeHover : editor.chrome }
                        contentItem: Text { id: crText; text: "Reset"; color: editor.ink; font.pixelSize: 13; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                        onClicked: { editor.mutate(function (e) { e.crop = null }); editor.cropLive = [0, 0, editor.natW, editor.natH] }
                    }
                    AbstractButton {
                        id: cropDone
                        anchors.verticalCenter: parent.verticalCenter
                        implicitHeight: 30; implicitWidth: cdText.implicitWidth + 28
                        hoverEnabled: true
                        focusPolicy: Qt.NoFocus
                        background: Rectangle { radius: 15; color: cropDone.hovered ? Qt.lighter(t.accent, 1.1) : t.accent }
                        contentItem: Text { id: cdText; text: "Done"; color: "white"; font.pixelSize: 13; font.weight: Font.DemiBold; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                        onClicked: editor.setTool("crop")
                    }
                }
                Text {
                    anchors.centerIn: parent
                    visible: editor.tool === "blur"
                    text: "Drag over what should be hidden"
                    color: editor.ink2; font.pixelSize: 13
                }
            }

            // ---- the picture
            Item {
                id: edStage
                anchors.top: optBar.bottom
                anchors.bottom: bottomBar.top
                anchors.left: parent.left; anchors.right: parent.right
                anchors.margins: 20

                BusyIndicator {
                    anchors.centerIn: parent
                    running: editor.kind === "image" && base.status === Image.Loading
                    visible: running
                }

                Item {
                    id: viewport
                    visible: editor.isPicture
                    width: editor.view[2] * editor.s
                    height: editor.view[3] * editor.s
                    anchors.centerIn: parent
                    clip: true

                    Item {
                        id: edPage
                        x: -editor.view[0] * editor.s
                        y: -editor.view[1] * editor.s
                        width: editor.natW * editor.s
                        height: editor.natH * editor.s

                        Image {
                            id: base
                            anchors.fill: parent
                            source: editor.kind === "image" ? editor.url : ""
                            autoTransform: true
                            asynchronous: true
                            mipmap: true
                            smooth: true
                        }
                        Repeater {
                            model: { editor.rev; return editor.ed.ops.filter(function (o) { return o.t === "blur" }) }
                            BlurPatch {}
                        }
                        Canvas {
                            id: drawn
                            anchors.fill: parent
                            property int skip: -1        // text being edited
                            property int moving: -1      // text being dragged
                            property real mdx: 0
                            property real mdy: 0
                            property var bounds: []
                            readonly property var deps: [editor.rev, editor.s, editor.url, editor.natW]
                            onDepsChanged: requestPaint()
                            onWidthChanged: requestPaint()
                            onHeightChanged: requestPaint()
                            onPaint: {
                                var ctx = getContext("2d")
                                ctx.reset()
                                ctx.scale(editor.s, editor.s)
                                var ops = editor.ed.ops, b = []
                                for (var i = 0; i < ops.length; i++) {
                                    if (i === skip || ops[i].t === "blur") continue
                                    b[i] = editor.drawOp(ctx, ops[i], i === moving ? mdx : 0, i === moving ? mdy : 0)
                                }
                                bounds = b
                            }
                        }
                        Canvas {
                            id: live
                            anchors.fill: parent
                            property var op: null
                            onOpChanged: requestPaint()
                            onPaint: {
                                var ctx = getContext("2d")
                                ctx.reset()
                                if (!op) return
                                ctx.scale(editor.s, editor.s)
                                if (op.t === "blur") {
                                    ctx.fillStyle = "rgba(128,128,128,0.55)"
                                    ctx.fillRect(op.p[0], op.p[1], op.p[2], op.p[3])
                                    ctx.lineWidth = 1.5 / editor.s
                                    ctx.strokeStyle = "rgba(255,255,255,0.9)"
                                    ctx.strokeRect(op.p[0], op.p[1], op.p[2], op.p[3])
                                } else editor.drawOp(ctx, op)
                            }
                        }

                        // crop frame
                        Item {
                            id: cropFrame
                            visible: editor.tool === "crop" && editor.cropLive !== null
                            anchors.fill: parent
                            readonly property var r: editor.cropLive || [0, 0, 0, 0]
                            readonly property real cx: r[0] * editor.s
                            readonly property real cy: r[1] * editor.s
                            readonly property real cw: r[2] * editor.s
                            readonly property real ch: r[3] * editor.s
                            readonly property color shade: Qt.rgba(0, 0, 0, 0.6)
                            Rectangle { x: 0; y: 0; width: parent.width; height: cropFrame.cy; color: cropFrame.shade }
                            Rectangle { x: 0; y: cropFrame.cy + cropFrame.ch; width: parent.width; height: parent.height - y; color: cropFrame.shade }
                            Rectangle { x: 0; y: cropFrame.cy; width: cropFrame.cx; height: cropFrame.ch; color: cropFrame.shade }
                            Rectangle { x: cropFrame.cx + cropFrame.cw; y: cropFrame.cy; width: parent.width - x; height: cropFrame.ch; color: cropFrame.shade }
                            Rectangle {
                                x: cropFrame.cx; y: cropFrame.cy; width: cropFrame.cw; height: cropFrame.ch
                                color: "transparent"
                                border.width: 1.5
                                border.color: "white"
                                // rule of thirds while dragging
                                Repeater {
                                    model: input.cropMode !== "" ? 2 : 0
                                    Rectangle { required property int index; x: (index + 1) * parent.width / 3; width: 1; height: parent.height; color: Qt.rgba(1, 1, 1, 0.45) }
                                }
                                Repeater {
                                    model: input.cropMode !== "" ? 2 : 0
                                    Rectangle { required property int index; y: (index + 1) * parent.height / 3; height: 1; width: parent.width; color: Qt.rgba(1, 1, 1, 0.45) }
                                }
                                Repeater {
                                    model: 4
                                    Rectangle {
                                        required property int index
                                        width: 14; height: 14; radius: 3
                                        color: "white"
                                        x: (index % 2 === 0 ? 0 : parent.width) - 7
                                        y: (index < 2 ? 0 : parent.height) - 7
                                    }
                                }
                            }
                        }

                        MouseArea {
                            id: input
                            anchors.fill: parent
                            enabled: editor.editable && editor.tool !== ""
                            hoverEnabled: true
                            preventStealing: true
                            property real sx: 0
                            property real sy: 0
                            property bool moved: false
                            property int textDrag: -1
                            property string cropMode: ""
                            property var cropStart: null
                            property string hoverMode: ""

                            function cropHit(x, y) {
                                var r = editor.cropLive, g = 14 / editor.s
                                var l = Math.abs(x - r[0]) < g, rt = Math.abs(x - (r[0] + r[2])) < g
                                var tp = Math.abs(y - r[1]) < g, bt = Math.abs(y - (r[1] + r[3])) < g
                                var inX = x > r[0] - g && x < r[0] + r[2] + g, inY = y > r[1] - g && y < r[1] + r[3] + g
                                var m = ""
                                if (tp && inX) m += "t"
                                if (bt && inX) m += "b"
                                if (l && inY) m += "l"
                                if (rt && inY) m += "r"
                                if (m === "" && x > r[0] && x < r[0] + r[2] && y > r[1] && y < r[1] + r[3]) m = "move"
                                return m
                            }
                            cursorShape: {
                                if (editor.tool === "crop") {
                                    var m = cropMode || hoverMode
                                    if (m === "move") return Qt.SizeAllCursor
                                    if (m === "tl" || m === "br") return Qt.SizeFDiagCursor
                                    if (m === "tr" || m === "bl") return Qt.SizeBDiagCursor
                                    if (m === "t" || m === "b") return Qt.SizeVerCursor
                                    if (m === "l" || m === "r") return Qt.SizeHorCursor
                                    return Qt.ArrowCursor
                                }
                                if (editor.tool === "text") return hoverMode === "text" ? Qt.SizeAllCursor : Qt.IBeamCursor
                                return Qt.CrossCursor
                            }
                            onPositionChanged: (m) => {
                                var x = m.x / editor.s, y = m.y / editor.s
                                if (!pressed) {
                                    hoverMode = editor.tool === "crop" ? cropHit(x, y)
                                              : editor.tool === "text" && editor.textHit(x, y) >= 0 ? "text" : ""
                                    return
                                }
                                var dx = x - sx, dy = y - sy
                                if (Math.hypot(dx, dy) * editor.s > 3) moved = true
                                var op = live.op
                                if (editor.tool === "pen" && op) {
                                    var n = op.p.length
                                    if (Math.hypot(x - op.p[n - 2], y - op.p[n - 1]) * editor.s >= 1.5) { op.p.push(x, y); live.requestPaint() }
                                } else if (editor.tool === "arrow" && op) {
                                    op.p[2] = x; op.p[3] = y
                                    live.requestPaint()
                                } else if (editor.tool === "blur" && op) {
                                    var cx = Math.max(0, Math.min(editor.natW, x)), cy = Math.max(0, Math.min(editor.natH, y))
                                    live.op = {t: "blur", p: [Math.min(sx, cx), Math.min(sy, cy), Math.abs(cx - sx), Math.abs(cy - sy)]}
                                } else if (editor.tool === "text" && textDrag >= 0 && moved) {
                                    drawn.moving = textDrag; drawn.mdx = dx; drawn.mdy = dy
                                    drawn.requestPaint()
                                } else if (editor.tool === "crop" && cropMode !== "") {
                                    var r0 = cropStart, W = editor.natW, H = editor.natH, minS = Math.max(16, 40 / editor.s)
                                    var L = r0[0], T = r0[1], R = r0[0] + r0[2], B = r0[1] + r0[3]
                                    if (cropMode === "move") {
                                        var ddx = Math.max(-L, Math.min(W - R, dx)), ddy = Math.max(-T, Math.min(H - B, dy))
                                        L += ddx; R += ddx; T += ddy; B += ddy
                                    } else {
                                        if (cropMode.indexOf("l") >= 0) L = Math.max(0, Math.min(R - minS, L + dx))
                                        if (cropMode.indexOf("r") >= 0) R = Math.min(W, Math.max(L + minS, R + dx))
                                        if (cropMode.indexOf("t") >= 0) T = Math.max(0, Math.min(B - minS, T + dy))
                                        if (cropMode.indexOf("b") >= 0) B = Math.min(H, Math.max(T + minS, B + dy))
                                    }
                                    editor.cropLive = [L, T, R - L, B - T]
                                }
                            }
                            onPressed: (m) => {
                                var x = m.x / editor.s, y = m.y / editor.s
                                sx = x; sy = y; moved = false
                                if (editor.tool !== "text") stageFocus.forceActiveFocus()
                                if (editor.tool === "pen") live.op = {t: "pen", c: editor.color.toString(), w: editor.strokeW, p: [x, y]}
                                else if (editor.tool === "arrow") live.op = {t: "arrow", c: editor.color.toString(), w: editor.strokeW, p: [x, y, x, y]}
                                else if (editor.tool === "blur") live.op = {t: "blur", p: [x, y, 0, 0]}
                                else if (editor.tool === "crop") { cropMode = cropHit(x, y); cropStart = editor.cropLive.slice() }
                                else if (editor.tool === "text") {
                                    if (textIn.visible) { editor.commitText(); textDrag = -2; return }
                                    textDrag = editor.textHit(x, y)
                                }
                            }
                            onReleased: (m) => {
                                var op = live.op
                                live.op = null
                                if (editor.tool === "pen" && op) editor.mutate(function (e) { e.ops.push(op) })
                                else if (editor.tool === "arrow" && op && Math.hypot(op.p[2] - op.p[0], op.p[3] - op.p[1]) * editor.s > 6)
                                    editor.mutate(function (e) { e.ops.push(op) })
                                else if (editor.tool === "blur" && op && op.p[2] * editor.s > 4 && op.p[3] * editor.s > 4) {
                                    op.p = op.p.map(Math.round)
                                    editor.mutate(function (e) { e.ops.push(op) })
                                } else if (editor.tool === "crop" && cropMode !== "") {
                                    cropMode = ""
                                    var r = editor.cropLive.map(Math.round)
                                    var full = r[0] <= 0 && r[1] <= 0 && r[2] >= editor.natW && r[3] >= editor.natH
                                    var was = JSON.stringify(editor.ed.crop)
                                    var now = full ? null : r
                                    if (JSON.stringify(now) !== was) editor.mutate(function (e) { e.crop = now })
                                } else if (editor.tool === "text") {
                                    var i = textDrag
                                    textDrag = -1
                                    drawn.moving = -1
                                    if (i === -2) return
                                    if (i >= 0 && moved) {
                                        var dx = m.x / editor.s - sx, dy = m.y / editor.s - sy
                                        editor.mutate(function (e) { e.ops[i].p = [e.ops[i].p[0] + dx, e.ops[i].p[1] + dy] })
                                    } else editor.startText(sx, sy, i)
                                }
                            }
                            onCanceled: { live.op = null; cropMode = ""; textDrag = -1; drawn.moving = -1; drawn.requestPaint() }
                        }

                        TextArea {
                            id: textIn
                            property int index: -1
                            property real ix: 0
                            property real iy: 0
                            property real size: 20
                            property string col: "#ffffff"
                            visible: false
                            x: ix * editor.s
                            y: iy * editor.s
                            padding: 0
                            leftPadding: 0; rightPadding: 0; topPadding: 0; bottomPadding: 0
                            background: Rectangle {
                                x: -6; y: -4
                                width: parent.width + 12; height: parent.height + 8
                                radius: 6
                                color: Qt.rgba(0, 0, 0, 0.25)
                                border.width: 1
                                border.color: Qt.rgba(1, 1, 1, 0.6)
                            }
                            font.family: "Sans"
                            font.bold: true
                            font.pixelSize: Math.max(1, Math.round(Math.round(size) * editor.s))
                            color: col
                            selectionColor: t.accent
                            selectedTextColor: "white"
                            wrapMode: TextEdit.NoWrap
                            selectByMouse: true
                            implicitWidth: Math.max(contentWidth + 2, font.pixelSize * 0.6)
                            placeholderText: ""
                            Keys.onReturnPressed: (e) => { if (e.modifiers & Qt.ShiftModifier) e.accepted = false; else editor.commitText() }
                            Keys.onEnterPressed: (e) => { if (e.modifiers & Qt.ShiftModifier) e.accepted = false; else editor.commitText() }
                            Keys.onEscapePressed: editor.cancelText()
                        }
                    }
                }

                // things that can't be drawn on: video still or a file card
                Column {
                    anchors.centerIn: parent
                    visible: editor.url !== "" && !editor.isPicture
                    spacing: 14
                    Item {
                        anchors.horizontalCenter: parent.horizontalCenter
                        readonly property string frame: root.attachFrames[editor.url] || ""
                        width: frame !== "" ? Math.min(edStage.width, edStage.height * 16 / 9) : 96
                        height: frame !== "" ? edStage.height - 60 : 96
                        Image {
                            anchors.fill: parent
                            visible: parent.frame !== ""
                            source: parent.frame
                            fillMode: Image.PreserveAspectFit
                            asynchronous: true
                        }
                        Rectangle {
                            visible: parent.frame === ""
                            anchors.fill: parent
                            radius: 20
                            color: editor.chrome
                            Icon { anchors.centerIn: parent; name: editor.kind; size: 44; tint: editor.ink2 }
                        }
                        Rectangle {
                            visible: parent.frame !== "" && editor.kind === "video"
                            anchors.centerIn: parent
                            width: 64; height: 64; radius: 32
                            color: Qt.rgba(0, 0, 0, 0.6)
                            Icon { anchors.centerIn: parent; anchors.horizontalCenterOffset: 3; name: "play"; size: 28; tint: "white" }
                        }
                    }
                    Text {
                        anchors.horizontalCenter: parent.horizontalCenter
                        text: root.fileName(editor.url)
                        color: editor.ink2; font.pixelSize: 14
                        textFormat: Text.PlainText
                        elide: Text.ElideMiddle
                        width: Math.min(implicitWidth, edStage.width)
                    }
                }
            }

            // ---- attachments strip, caption and send
            Column {
                id: bottomBar
                anchors.left: parent.left; anchors.right: parent.right; anchors.bottom: parent.bottom
                anchors.bottomMargin: 18
                spacing: 14

                Flickable {
                    id: thumbStrip
                    anchors.horizontalCenter: parent.horizontalCenter
                    width: Math.min(contentWidth, parent.width - 40)
                    height: 70
                    contentWidth: thumbRow.width + 12
                    contentHeight: height
                    flickableDirection: Flickable.HorizontalFlick
                    boundsBehavior: Flickable.StopAtBounds
                    clip: true
                    function ensureCurrent() {
                        var maxX = Math.max(0, contentWidth - width)
                        var x = editor.cur * 66
                        if (x < contentX) contentX = x
                        else if (x + 70 > contentX + width) contentX = Math.min(maxX, x + 70 - width)
                    }
                    Connections {
                        target: editor
                        function onCurChanged() { Qt.callLater(thumbStrip.ensureCurrent) }
                    }
                    Row {
                        id: thumbRow
                        x: 6; y: 6
                        spacing: 8
                        Repeater {
                            model: root.attachments
                            Rectangle {
                                id: th
                                required property string modelData
                                required property int index
                                readonly property string type: root.fileIcon(modelData)
                                width: 58; height: 58; radius: 10
                                color: editor.chrome
                                border.width: editor.cur === index ? 2 : 0
                                border.color: t.accent
                                Icon { anchors.centerIn: parent; visible: thImg.status !== Image.Ready; name: th.type; size: 22; tint: editor.ink2 }
                                Image {
                                    id: thImg
                                    anchors.fill: parent
                                    anchors.margins: editor.cur === th.index ? 3 : 0
                                    source: th.type === "image" ? th.modelData : (root.attachFrames[th.modelData] || "")
                                    sourceSize.height: 116
                                    fillMode: Image.PreserveAspectCrop
                                    asynchronous: true
                                    autoTransform: true
                                    layer.enabled: true
                                    layer.smooth: true
                                }
                                HoverHandler { id: thHover }
                                TapHandler { onTapped: editor.select(th.index) }
                                Rectangle {
                                    visible: thHover.hovered
                                    anchors.right: parent.right; anchors.top: parent.top
                                    anchors.margins: -6
                                    width: 22; height: 22; radius: 11
                                    color: thx.hovered ? "#000" : Qt.rgba(0, 0, 0, 0.75)
                                    border.width: 1; border.color: Qt.rgba(1, 1, 1, 0.25)
                                    Icon { anchors.centerIn: parent; name: "x"; size: 12; tint: "white" }
                                    HoverHandler { id: thx; cursorShape: Qt.PointingHandCursor }
                                    TapHandler { onTapped: editor.remove(th.index) }
                                }
                            }
                        }
                        AbstractButton {
                            id: addMore
                            width: 58; height: 58
                            hoverEnabled: true
                            focusPolicy: Qt.NoFocus
                            ToolTip.visible: hovered
                            ToolTip.text: "Add files (or drop / paste them)"
                            ToolTip.delay: 500
                            background: Rectangle { radius: 10; color: "transparent"; border.width: 1.5; border.color: addMore.hovered ? editor.ink : editor.ink2 }
                            contentItem: Item { Icon { anchors.centerIn: parent; name: "plus"; size: 22; tint: addMore.hovered ? editor.ink : editor.ink2 } }
                            onClicked: root.pickFiles()
                        }
                    }
                }

                RowLayout {
                    anchors.horizontalCenter: parent.horizontalCenter
                    width: Math.min(720, parent.width - 40)
                    spacing: 10
                    Rectangle {
                        Layout.fillWidth: true
                        Layout.preferredHeight: 46
                        radius: 23
                        color: Qt.rgba(1, 1, 1, 0.09)
                        border.width: caption.activeFocus ? 1 : 0
                        border.color: t.accent
                        TextField {
                            id: caption
                            anchors.fill: parent
                            anchors.leftMargin: 18; anchors.rightMargin: 18
                            placeholderText: "Add a caption…"
                            placeholderTextColor: editor.ink2
                            color: editor.ink
                            selectionColor: t.accent
                            selectedTextColor: "white"
                            font.pixelSize: 15
                            background: null
                            verticalAlignment: TextInput.AlignVCenter
                            Keys.onReturnPressed: editor.send()
                            Keys.onEnterPressed: editor.send()
                            Keys.onPressed: (event) => {
                                if (event.matches(StandardKey.Paste) && root.pasteAttachments()) event.accepted = true
                            }
                        }
                    }
                    AbstractButton {
                        id: edSend
                        Layout.preferredWidth: 46; Layout.preferredHeight: 46
                        hoverEnabled: true
                        focusPolicy: Qt.NoFocus
                        enabled: root.attachments.length > 0 && root.loggedIn
                        opacity: enabled ? 1 : 0.5
                        ToolTip.visible: hovered
                        ToolTip.text: root.attachments.length > 1 ? "Send " + root.attachments.length + " files" : "Send"
                        ToolTip.delay: 500
                        background: Rectangle { radius: 23; color: edSend.hovered ? Qt.lighter(t.accent, 1.1) : t.accent }
                        contentItem: Item { Icon { anchors.centerIn: parent; name: "send"; size: 20; tint: t.accentFg } }
                        onClicked: editor.send()
                    }
                }
            }

            DropArea {
                id: edDrop
                anchors.fill: parent
                onEntered: (d) => { if (!d.hasUrls) d.accepted = false }
                onDropped: (d) => { if (d.hasUrls) root.addAttachments(d.urls) }
                Rectangle {
                    anchors.fill: parent
                    anchors.margins: 16
                    visible: edDrop.containsDrag
                    radius: 18
                    color: Qt.rgba(t.accent.r, t.accent.g, t.accent.b, 0.14)
                    border.width: 2
                    border.color: t.accent
                    Column {
                        anchors.centerIn: parent
                        spacing: 10
                        Icon { anchors.horizontalCenter: parent.horizontalCenter; name: "clip"; size: 34; tint: t.accent }
                        Text { text: "Drop files to add"; color: t.accent; font.pixelSize: 18; font.weight: Font.DemiBold }
                    }
                }
            }
        }
    }

    // ---- image generation progress
    Rectangle {
        id: genCard
        parent: Overlay.overlay
        z: 1000
        visible: root.gen !== null
        width: 360
        height: genCol.implicitHeight + 28
        x: parent ? parent.width - width - 24 : 0
        y: parent ? parent.height - height - 96 : 0
        radius: 14
        color: t.raised
        border.width: 1
        border.color: t.line
        layer.enabled: false
        readonly property bool failed: root.gen !== null && root.gen.error !== ""

        ColumnLayout {
            id: genCol
            anchors.left: parent.left; anchors.right: parent.right; anchors.top: parent.top
            anchors.margins: 14
            spacing: 8
            RowLayout {
                Layout.fillWidth: true
                spacing: 10
                Rectangle {
                    Layout.preferredWidth: 34; Layout.preferredHeight: 34
                    radius: 17
                    color: genCard.failed ? Qt.rgba(t.danger.r, t.danger.g, t.danger.b, 0.15) : t.accentSoft
                    Icon {
                        id: genIcon
                        anchors.centerIn: parent
                        name: genCard.failed ? "info" : "sparkles"
                        size: 18
                        tint: genCard.failed ? t.danger : t.accent
                        SequentialAnimation on opacity {
                            running: genCard.visible && !genCard.failed
                            loops: Animation.Infinite
                            NumberAnimation { to: 0.35; duration: 700; easing.type: Easing.InOutSine }
                            NumberAnimation { to: 1; duration: 700; easing.type: Easing.InOutSine }
                            onStopped: genIcon.opacity = 1
                        }
                    }
                }
                ColumnLayout {
                    Layout.fillWidth: true
                    spacing: 1
                    Text {
                        Layout.fillWidth: true
                        text: genCard.failed ? "Image generation failed" : (root.genStatus !== "" ? root.genStatus : "Generating image…")
                        color: t.text; font.pixelSize: 14; font.weight: Font.DemiBold
                        elide: Text.ElideRight
                    }
                    RowLayout {
                        Layout.fillWidth: true
                        spacing: 0
                        Text {
                            Layout.fillWidth: true
                            text: root.gen === null ? "" : root.gen.skillName + " · " + root.providerLabel(root.gen.provider)
                            color: t.text2; font.pixelSize: 12
                            elide: Text.ElideRight
                            textFormat: Text.PlainText
                        }
                        Text {   // never elided: the time is what you watch
                            visible: !genCard.failed
                            text: " · " + Math.floor(root.genSecs / 60) + ":" + ("0" + root.genSecs % 60).slice(-2)
                            color: t.text2; font.pixelSize: 12
                            font.features: { "tnum": 1 }
                        }
                    }
                }
                IconButton {
                    iconName: "x"; size: 30; iconSize: 16
                    tip: genCard.failed ? "Dismiss" : "Cancel"
                    onClicked: root.cancelGeneration()
                }
            }
            // indeterminate bar: neither API reports progress
            Rectangle {
                Layout.fillWidth: true
                Layout.preferredHeight: 4
                visible: !genCard.failed
                radius: 2
                color: t.field
                clip: true
                Rectangle {
                    id: genBar
                    width: parent.width * 0.35
                    height: parent.height
                    radius: 2
                    color: t.accent
                    NumberAnimation on x {
                        running: genCard.visible && !genCard.failed
                        from: -genBar.width; to: genBar.parent.width
                        duration: 1400
                        loops: Animation.Infinite
                        easing.type: Easing.InOutQuad
                    }
                }
            }
            Text {
                Layout.fillWidth: true
                visible: genCard.failed
                text: root.gen !== null ? root.gen.error : ""
                color: t.text2; font.pixelSize: 12
                wrapMode: Text.WordWrap
                maximumLineCount: 6
                elide: Text.ElideRight
                textFormat: Text.PlainText
            }
            Row {
                visible: genCard.failed
                Layout.alignment: Qt.AlignRight
                spacing: 8
                AbstractButton {
                    id: genEdit
                    implicitHeight: 30; implicitWidth: geText.implicitWidth + 28
                    hoverEnabled: true
                    background: Rectangle { radius: 15; color: genEdit.hovered ? t.hover : t.field }
                    contentItem: Text { id: geText; text: "Edit prompt"; color: t.text; font.pixelSize: 13; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                    onClicked: { var g = root.gen; root.gen = null; imageDialog.skill = g.skill; imageDialog.provider = g.provider; imageDialog.openWith(g.prompt) }
                }
                AbstractButton {
                    id: genRetry
                    implicitHeight: 30; implicitWidth: grText.implicitWidth + 28
                    hoverEnabled: true
                    background: Rectangle { radius: 15; color: genRetry.hovered ? Qt.lighter(t.accent, 1.1) : t.accent }
                    contentItem: Text { id: grText; text: "Try again"; color: t.accentFg; font.pixelSize: 13; font.weight: Font.DemiBold; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                    onClicked: { var g = root.gen; root.startGeneration(g.skill, g.skillName, g.provider, g.prompt) }
                }
            }
        }
    }

    // ---- forward target picker
    Popup {
        id: forwardPicker
        property string msgId: ""
        property var picked: ({})
        property int pickedCount: 0
        function openFor(id) {
            msgId = id; picked = ({}); pickedCount = 0
            pickSearch.text = ""
            root.call("pickSearch", "")
            open()
            pickSearch.forceActiveFocus()
        }
        function toggle(jid) {
            var p = Object.assign({}, picked)   // a new object, or bindings don't see the change
            if (p[jid]) delete p[jid]; else p[jid] = true
            picked = p
            pickedCount = Object.keys(p).length
        }
        anchors.centerIn: Overlay.overlay
        width: 420
        height: Math.min(root.height - 80, 600)
        modal: true
        padding: 0
        background: Rectangle { radius: 16; color: t.raised; border.width: 1; border.color: t.line }
        Overlay.modal: Rectangle { color: Qt.rgba(0, 0, 0, 0.5) }
        onClosed: composer.forceActiveFocus()

        ColumnLayout {
            anchors.fill: parent
            spacing: 0
            RowLayout {
                Layout.fillWidth: true
                Layout.preferredHeight: 60
                Layout.leftMargin: 10
                Layout.rightMargin: 16
                IconButton { iconName: "x"; onClicked: forwardPicker.close() }
                Text { Layout.fillWidth: true; text: "Forward message to"; color: t.text; font.pixelSize: 16; font.weight: Font.DemiBold }
            }
            Rectangle {
                Layout.fillWidth: true
                Layout.leftMargin: 14
                Layout.rightMargin: 14
                Layout.preferredHeight: 38
                radius: 19
                color: t.dark ? t.bg : t.field
                Icon { id: psIcon; x: 12; anchors.verticalCenter: parent.verticalCenter; name: "search"; size: 16; tint: t.text3 }
                TextField {
                    id: pickSearch
                    anchors.left: psIcon.right
                    anchors.right: parent.right
                    anchors.verticalCenter: parent.verticalCenter
                    leftPadding: 8
                    placeholderText: "Search chats and contacts"
                    placeholderTextColor: t.text3
                    color: t.text
                    background: null
                    onTextChanged: root.call("pickSearch", text)
                    Keys.onEscapePressed: forwardPicker.close()
                    Keys.onReturnPressed: if (pickList.count > 0) forwardPicker.toggle(pickModel.data(pickModel.index(0, 0), 257))
                }
            }
            ListView {
                id: pickList
                WheelScroll { flick: pickList }
                Layout.fillWidth: true
                Layout.fillHeight: true
                Layout.topMargin: 8
                clip: true
                model: pickModel
                boundsBehavior: Flickable.StopAtBounds
                ScrollBar.vertical: ScrollBar {}
                delegate: Item {
                    id: pk
                    required property string jid
                    required property string name
                    required property string sub
                    required property string avatar
                    required property string initials
                    required property string tint
                    readonly property bool on: forwardPicker.picked[jid] === true
                    width: ListView.view.width
                    height: 58
                    Rectangle { anchors.fill: parent; anchors.leftMargin: 8; anchors.rightMargin: 8; radius: 10; color: pk.on ? t.accentSoft : (pkMa.containsMouse ? t.raisedHover : "transparent") }
                    Rectangle {
                        id: box
                        x: 22; anchors.verticalCenter: parent.verticalCenter
                        width: 20; height: 20; radius: 6
                        color: pk.on ? t.accent : "transparent"
                        border.width: pk.on ? 0 : 2
                        border.color: t.text3
                        Icon { anchors.centerIn: parent; visible: pk.on; name: "check"; size: 14; tint: t.accentFg }
                    }
                    Avatar {
                        id: pkAv
                        anchors.left: box.right; anchors.leftMargin: 14
                        anchors.verticalCenter: parent.verticalCenter
                        width: 40; height: 40
                        source: pk.avatar; initials: pk.initials; tint: pk.tint
                    }
                    Column {
                        anchors.left: pkAv.right; anchors.leftMargin: 12
                        anchors.right: parent.right; anchors.rightMargin: 20
                        anchors.verticalCenter: parent.verticalCenter
                        Text { width: parent.width; text: pk.name; color: t.text; font.pixelSize: 14; elide: Text.ElideRight }
                        Text { text: pk.sub; color: t.text3; font.pixelSize: 12 }
                    }
                    MouseArea { id: pkMa; anchors.fill: parent; hoverEnabled: true; onClicked: forwardPicker.toggle(pk.jid) }
                }
            }
            Rectangle {
                Layout.fillWidth: true
                Layout.preferredHeight: 64
                color: "transparent"
                Rectangle { width: parent.width; height: 1; color: t.line }
                Text {
                    anchors.left: parent.left; anchors.leftMargin: 20
                    anchors.verticalCenter: parent.verticalCenter
                    text: forwardPicker.pickedCount === 0 ? "Select chats" : forwardPicker.pickedCount + " selected"
                    color: t.text2; font.pixelSize: 13
                }
                AbstractButton {
                    id: fwdSend
                    anchors.right: parent.right; anchors.rightMargin: 16
                    anchors.verticalCenter: parent.verticalCenter
                    enabled: forwardPicker.pickedCount > 0
                    implicitWidth: fwdRow.implicitWidth + 32; implicitHeight: 40
                    hoverEnabled: true
                    background: Rectangle { radius: 20; color: !fwdSend.enabled ? t.field : (fwdSend.hovered ? Qt.lighter(t.accent, 1.1) : t.accent) }
                    contentItem: Item {
                        Row {
                            id: fwdRow
                            anchors.centerIn: parent
                            spacing: 8
                            Icon { name: "send"; size: 16; tint: fwdSend.enabled ? t.accentFg : t.text3; anchors.verticalCenter: parent.verticalCenter }
                            Text { text: "Forward"; color: fwdSend.enabled ? t.accentFg : t.text3; font.weight: Font.DemiBold; anchors.verticalCenter: parent.verticalCenter }
                        }
                    }
                    onClicked: {
                        root.call("forward", forwardPicker.msgId, Object.keys(forwardPicker.picked).join(","))
                        forwardPicker.close()
                    }
                }
            }
        }
    }

    // ---- emoji picker
    Popup {
        id: emojiPicker
        property bool reactMode: false
        property string reactTo: ""
        function toggle(react, id) {
            if (visible && !react) { close(); return }
            reactMode = react; reactTo = id
            emojiSearch.text = ""
            root.call("emojiGroup", "Recent")
            tabs.current = "Recent"
            open()
            emojiSearch.forceActiveFocus()
        }
        x: 376
        y: root.height - height - 80
        width: 400
        height: 440
        padding: 10
        background: Rectangle { radius: 16; color: t.raised; border.width: 1; border.color: t.line }
        onClosed: composer.forceActiveFocus()

        readonly property var groupIcons: ({
            "Recent": "🕘", "Smileys & Emotion": "😀", "People & Body": "👋", "Animals & Nature": "🐻",
            "Food & Drink": "🍔", "Travel & Places": "✈️", "Activities": "⚽", "Objects": "💡",
            "Symbols": "❤️", "Flags": "🏁"
        })

        ColumnLayout {
            anchors.fill: parent
            spacing: 8

            Rectangle {
                Layout.fillWidth: true
                Layout.preferredHeight: 38
                radius: 19
                color: t.dark ? t.bg : t.field
                Icon { id: esIcon; x: 12; anchors.verticalCenter: parent.verticalCenter; name: "search"; size: 16; tint: t.text3 }
                TextField {
                    id: emojiSearch
                    anchors.left: esIcon.right
                    anchors.right: parent.right
                    anchors.verticalCenter: parent.verticalCenter
                    leftPadding: 8
                    placeholderText: emojiPicker.reactMode ? "React with…" : "Search emoji"
                    placeholderTextColor: t.text3
                    color: t.text
                    background: null
                    onTextChanged: root.call("emojiSearch", text)
                    Keys.onReturnPressed: if (grid.count > 0) grid.pick(emojiModel.data(emojiModel.index(0, 0), 257))
                    Keys.onEscapePressed: emojiPicker.close()
                }
            }
            Row {
                id: tabs
                property string current: "Recent"
                visible: emojiSearch.text === ""
                Layout.alignment: Qt.AlignHCenter
                spacing: 2
                Repeater {
                    model: root.emojiGroups
                    delegate: AbstractButton {
                        required property string modelData
                        width: 36; height: 34
                        hoverEnabled: true
                        ToolTip.visible: hovered
                        ToolTip.text: modelData
                        ToolTip.delay: 500
                        background: Rectangle {
                            radius: 8
                            color: tabs.current === modelData ? t.accentSoft : (parent.hovered ? t.raisedHover : "transparent")
                            Rectangle {
                                visible: tabs.current === modelData
                                anchors.bottom: parent.bottom; anchors.horizontalCenter: parent.horizontalCenter
                                width: 16; height: 2; radius: 1; color: t.accent
                            }
                        }
                        contentItem: Text { text: emojiPicker.groupIcons[modelData] || "•"; font.pixelSize: 18; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                        onClicked: { tabs.current = modelData; root.call("emojiGroup", modelData); grid.positionViewAtBeginning() }
                    }
                }
            }
            GridView {
                id: grid
                WheelScroll { flick: grid }
                Layout.fillWidth: true
                Layout.fillHeight: true
                clip: true
                model: emojiModel
                cellWidth: Math.floor(width / 9)
                cellHeight: cellWidth
                boundsBehavior: Flickable.StopAtBounds
                ScrollBar.vertical: ScrollBar {}
                property string hoverName: ""
                function pick(e) {
                    if (emojiPicker.reactMode) {
                        root.call("react", emojiPicker.reactTo, e)
                        emojiPicker.close()
                    } else {
                        root.insertEmoji(e)
                    }
                }
                delegate: AbstractButton {
                    required property string e
                    required property string name
                    width: grid.cellWidth
                    height: grid.cellHeight
                    hoverEnabled: true
                    onHoveredChanged: if (hovered) grid.hoverName = name
                    background: Rectangle { radius: 8; color: parent.hovered ? t.raisedHover : "transparent" }
                    contentItem: Text { text: e; font.pixelSize: 25; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                    onClicked: grid.pick(e)
                }
            }
            Text {
                Layout.fillWidth: true
                text: grid.hoverName !== "" ? grid.hoverName : " "
                color: t.text2
                font.pixelSize: 12
                elide: Text.ElideRight
                horizontalAlignment: Text.AlignHCenter
            }
        }
    }

    // ---- XMPP Sign in
    Popup {
        id: loginPopup
        visible: root.loginRequired
        modal: true
        closePolicy: Popup.NoAutoClose
        anchors.centerIn: Overlay.overlay
        width: Math.min(420, root.width - 32)
        padding: 30
        background: Rectangle { radius: 20; color: t.raised; border.width: 1; border.color: t.line }
        Overlay.modal: Rectangle { color: Qt.rgba(0, 0, 0, 0.55) }
        onOpened: {
            if (jidInput.text === "" && root.loginJid !== "") jidInput.text = root.loginJid
            if (jidInput.text === "") jidInput.forceActiveFocus()
            else passInput.forceActiveFocus()
        }
        ColumnLayout {
            width: parent.width
            spacing: 14
            RowLayout {
                spacing: 12
                AppMark { size: 42 }
                ColumnLayout {
                    spacing: 2
                    Text { text: "Sign in to Stanza"; color: t.text; font.pixelSize: 20; font.weight: Font.Bold }
                    Text { text: "Connect your XMPP account"; color: t.text2; font.pixelSize: 13 }
                }
            }
            ColumnLayout {
                Layout.fillWidth: true
                spacing: 6
                Text { text: "Jabber ID (JID)"; color: t.text2; font.pixelSize: 12; font.weight: Font.Medium }
                Rectangle {
                    Layout.fillWidth: true; Layout.preferredHeight: 40; radius: 10
                    color: t.field; border.width: 1; border.color: jidInput.activeFocus ? t.accent : t.line
                    TextInput {
                        id: jidInput
                        anchors.fill: parent; anchors.leftMargin: 12; anchors.rightMargin: 12
                        verticalAlignment: Text.AlignVCenter
                        color: t.text; selectionColor: t.accent; selectedTextColor: t.accentFg
                        font.pixelSize: 14; clip: true
                        text: root.loginJid
                        Keys.onReturnPressed: passInput.forceActiveFocus()
                        Keys.onEnterPressed: passInput.forceActiveFocus()
                        Text {
                            anchors.fill: parent; verticalAlignment: Text.AlignVCenter
                            text: "user@example.org"; color: t.text3; font.pixelSize: 14
                            visible: jidInput.text === ""
                        }
                    }
                }
            }
            ColumnLayout {
                Layout.fillWidth: true
                spacing: 6
                Text { text: "Password"; color: t.text2; font.pixelSize: 12; font.weight: Font.Medium }
                Rectangle {
                    Layout.fillWidth: true; Layout.preferredHeight: 40; radius: 10
                    color: t.field; border.width: 1; border.color: passInput.activeFocus ? t.accent : t.line
                    TextInput {
                        id: passInput
                        anchors.fill: parent; anchors.leftMargin: 12; anchors.rightMargin: 12
                        verticalAlignment: Text.AlignVCenter
                        echoMode: TextInput.Password
                        color: t.text; selectionColor: t.accent; selectedTextColor: t.accentFg
                        font.pixelSize: 14; clip: true
                        Keys.onReturnPressed: if (jidInput.text.trim() !== "" && passInput.text !== "") root.call("login", jidInput.text.trim(), passInput.text)
                        Keys.onEnterPressed: if (jidInput.text.trim() !== "" && passInput.text !== "") root.call("login", jidInput.text.trim(), passInput.text)
                        Text {
                            anchors.fill: parent; verticalAlignment: Text.AlignVCenter
                            text: "Account password"; color: t.text3; font.pixelSize: 14
                            visible: passInput.text === ""
                        }
                    }
                }
            }
            Text {
                Layout.fillWidth: true
                visible: root.loginError !== ""
                text: root.loginError
                color: t.danger
                font.pixelSize: 13
                wrapMode: Text.WordWrap
            }
            AbstractButton {
                id: signInBtn
                Layout.fillWidth: true; Layout.preferredHeight: 42
                enabled: jidInput.text.trim() !== "" && passInput.text !== ""
                hoverEnabled: true
                background: Rectangle {
                    radius: 10
                    color: !signInBtn.enabled ? t.line : (signInBtn.hovered ? Qt.lighter(t.accent, 1.08) : t.accent)
                }
                contentItem: Text {
                    text: "Sign in"
                    color: signInBtn.enabled ? t.accentFg : t.text3
                    font.pixelSize: 14; font.weight: Font.DemiBold
                    horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter
                }
                onClicked: root.call("login", jidInput.text.trim(), passInput.text)
            }
            AbstractButton {
                id: importGajimLoginBtn
                visible: root.gajimAvailable
                Layout.fillWidth: true; Layout.preferredHeight: 36
                hoverEnabled: true
                background: Rectangle {
                    radius: 10
                    color: importGajimLoginBtn.hovered ? t.hover : "transparent"
                    border.width: 1; border.color: t.line
                }
                contentItem: Text {
                    text: "Import Gajim history first"
                    color: t.text2; font.pixelSize: 13; font.weight: Font.Medium
                    horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter
                }
                onClicked: root.call("importGajim")
            }
        }
    }
}
