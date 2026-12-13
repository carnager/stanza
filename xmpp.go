package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.mau.fi/libsignal/protocol"
	"mellium.im/sasl"
	"mellium.im/xmlstream"
	"mellium.im/xmpp"
	"mellium.im/xmpp/carbons"
	"mellium.im/xmpp/disco"
	"mellium.im/xmpp/disco/items"
	"mellium.im/xmpp/history"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/ping"
	"mellium.im/xmpp/pubsub"
	"mellium.im/xmpp/roster"
	"mellium.im/xmpp/stanza"
	"mellium.im/xmpp/upload"
)

// UI is what the XMPP layer needs from the frontend. All calls may come from
// arbitrary goroutines; implementations must hop to the Qt main thread.
type UI interface {
	ShowLogin(jid, errMsg string)
	LoggedIn()
	LoggedOut()
	Status(text string)
	Changed(chat string)
	PresenceChanged(chat string)
	Incoming(m Msg)
	ChatRemoved(chat string)
}

type Contact struct {
	JID  string
	Name string
}

type presenceInfo struct {
	show   string // "", "chat", "away", "xa", "dnd"
	status string
}

const (
	nsChatStates    = "http://jabber.org/protocol/chatstates"
	nsReceipts      = "urn:xmpp:receipts"
	nsChatMarkers   = "urn:xmpp:chat-markers:0"
	nsCorrection    = "urn:xmpp:message-correct:0"
	nsReactions     = "urn:xmpp:reactions:0"
	nsReply         = "urn:xmpp:reply:0"
	nsRetract1      = "urn:xmpp:message-retract:1"
	nsRetract0      = "urn:xmpp:message-retract:0"
	nsSID           = "urn:xmpp:sid:0"
	nsOOB           = "jabber:x:oob"
	nsAvatarMeta    = "urn:xmpp:avatar:metadata"
	nsAvatarData    = "urn:xmpp:avatar:data"
	nsVCard         = "vcard-temp"
	nsVCardUpdate   = "vcard-temp:x:update"
	nsPubSubEvent   = "http://jabber.org/protocol/pubsub#event"
	nsCarbons2      = "urn:xmpp:carbons:2"
	nsForward0      = "urn:xmpp:forward:0"
	nsDelay         = "urn:xmpp:delay"
	nsMAM2          = "urn:xmpp:mam:2"
	nsDiscoInfo     = "http://jabber.org/protocol/disco#info"
	nsPing          = "urn:xmpp:ping"
)

type XMPP struct {
	dataDir  string
	cacheDir string
	mediaDir string
	store    *MsgStore
	omemo    *OMEMOStore
	ui       UI
	avatars  *Avatars
	links    *Links

	mu          sync.RWMutex
	sess        *xmpp.Session
	accountJID  jid.JID
	password    string
	connected   bool
	stopped     bool
	uploadHost  jid.JID
	presence    map[string]map[string]presenceInfo
	typing      map[string]time.Time
	lastTyping  map[string]time.Time
	cancelLoop  context.CancelFunc
	loopRunning bool

	dlMu   sync.Mutex
	dlBusy map[string]bool
	dlSem  chan struct{}

	httpClient *http.Client
}

func NewXMPP(dataDir, cacheDir string, store *MsgStore, ui UI) (*XMPP, error) {
	mediaDir := filepath.Join(cacheDir, "media")
	if err := os.MkdirAll(mediaDir, 0o700); err != nil {
		return nil, err
	}
	omemoStore, err := OpenOMEMOStore(filepath.Join(dataDir, "omemo.db"))
	if err != nil {
		return nil, err
	}
	x := &XMPP{
		dataDir:    dataDir,
		cacheDir:   cacheDir,
		mediaDir:   mediaDir,
		store:      store,
		omemo:      omemoStore,
		ui:         ui,
		presence:   map[string]map[string]presenceInfo{},
		typing:     map[string]time.Time{},
		lastTyping: map[string]time.Time{},
		dlBusy:     map[string]bool{},
		dlSem:      make(chan struct{}, 3),
		httpClient: &http.Client{Timeout: 60 * time.Second},
	}
	if ac, err := LoadCredentials(dataDir); err == nil && ac.JID != "" {
		if j, err := jid.Parse(ac.JID); err == nil {
			x.accountJID = j.Bare()
			x.password = ac.Password
		}
	}
	return x, nil
}

func (x *XMPP) Start() {
	ac, err := LoadCredentials(x.dataDir)
	if err != nil || ac.JID == "" || ac.Password == "" {
		x.ui.ShowLogin(ac.JID, "")
		return
	}
	j, err := jid.Parse(ac.JID)
	if err != nil {
		x.ui.ShowLogin(ac.JID, "Invalid JID: "+err.Error())
		return
	}
	x.mu.Lock()
	x.accountJID = j.Bare()
	x.password = ac.Password
	x.mu.Unlock()
	x.startLoop()
}

func (x *XMPP) Login(jidStr, password string) error {
	j, err := jid.Parse(strings.TrimSpace(jidStr))
	if err != nil || j.Localpart() == "" || j.Domainpart() == "" {
		return errors.New("enter a valid Jabber ID (e.g. user@example.org)")
	}
	bare := j.Bare()
	// Test connection & authentication synchronously before saving credentials.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	sess, err := dialXMPPSession(ctx, bare, password)
	if err != nil {
		return fmt.Errorf("sign in failed: %w", err)
	}
	_ = sess.Close()

	if err := SaveCredentials(x.dataDir, AccountCredentials{JID: bare.String(), Password: password}); err != nil {
		return err
	}
	x.mu.Lock()
	x.accountJID = bare
	x.password = password
	x.stopped = false
	x.mu.Unlock()
	x.startLoop()
	return nil
}

func (x *XMPP) Logout() {
	x.mu.Lock()
	j := x.accountJID.String()
	cancel := x.cancelLoop
	sess := x.sess
	x.sess = nil
	x.connected = false
	x.password = ""
	x.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if sess != nil {
		_ = sess.Close()
	}
	ClearCredentials(x.dataDir, j)
	x.ui.LoggedOut()
	x.ui.Status("Signed out")
}

func (x *XMPP) Stop() {
	x.mu.Lock()
	x.stopped = true
	cancel := x.cancelLoop
	sess := x.sess
	x.sess = nil
	x.connected = false
	x.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if sess != nil {
		_ = sess.Close()
	}
	if x.omemo != nil {
		_ = x.omemo.Close()
	}
}

func (x *XMPP) IsConnected() bool {
	x.mu.RLock()
	defer x.mu.RUnlock()
	return x.connected && x.sess != nil
}

func (x *XMPP) session() *xmpp.Session {
	x.mu.RLock()
	defer x.mu.RUnlock()
	return x.sess
}

func (x *XMPP) ownJID() string {
	x.mu.RLock()
	defer x.mu.RUnlock()
	return bareJID(x.accountJID.String())
}

func (x *XMPP) ownName() string {
	j := x.ownJID()
	if local, _, ok := strings.Cut(j, "@"); ok && local != "" {
		return local
	}
	return "You"
}

func dialXMPPSession(ctx context.Context, account jid.JID, password string) (*xmpp.Session, error) {
	// Bind a stable-ish resource name for Stanza.
	resJID, err := account.WithResource("Stanza." + uuid.NewString()[:8])
	if err != nil {
		resJID = account
	}
	tlsCfg := &tls.Config{
		ServerName: account.Domainpart(),
		MinVersion: tls.VersionTLS12,
	}
	return xmpp.DialClientSession(
		ctx, resJID,
		xmpp.StartTLS(tlsCfg),
		xmpp.SASL("", password, sasl.ScramSha256Plus, sasl.ScramSha256, sasl.ScramSha1Plus, sasl.ScramSha1, sasl.Plain),
		xmpp.BindResource(),
	)
}

func (x *XMPP) startLoop() {
	x.mu.Lock()
	if x.cancelLoop != nil {
		x.cancelLoop()
	}
	ctx, cancel := context.WithCancel(context.Background())
	x.cancelLoop = cancel
	x.loopRunning = true
	x.mu.Unlock()
	go x.runLoop(ctx)
}

func (x *XMPP) runLoop(ctx context.Context) {
	backoff := 2 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		x.mu.RLock()
		acc := x.accountJID
		pw := x.password
		stopped := x.stopped
		x.mu.RUnlock()
		if stopped || acc.Localpart() == "" || pw == "" {
			return
		}

		x.ui.Status("Connecting to " + acc.Domainpart() + "…")
		dialCtx, dialCancel := context.WithTimeout(ctx, 25*time.Second)
		sess, err := dialXMPPSession(dialCtx, acc, pw)
		dialCancel()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			x.ui.Status(fmt.Sprintf("Reconnect in %s (%v)", backoff, err))
			select {
			case <-time.After(backoff):
			case <-ctx.Done():
				return
			}
			backoff = min(backoff*2, 60*time.Second)
			continue
		}

		backoff = 2 * time.Second
		x.mu.Lock()
		x.sess = sess
		x.connected = true
		x.mu.Unlock()

		x.ui.LoggedIn()
		x.ui.Status("")

		// Start post-connect bootstrap + ping keepalive in background.
		sessCtx, sessCancel := context.WithCancel(ctx)
		go x.bootstrapSession(sessCtx, sess)
		go x.pingLoop(sessCtx, sess)

		// Serve incoming stanzas until disconnected.
		serveErr := sess.Serve(xmpp.HandlerFunc(func(t xmlstream.TokenReadEncoder, start *xml.StartElement) error {
			return x.handleStanza(sessCtx, t, start)
		}))

		sessCancel()
		_ = sess.Close()

		x.mu.Lock()
		if x.sess == sess {
			x.sess = nil
			x.connected = false
		}
		x.mu.Unlock()

		if ctx.Err() != nil {
			return
		}
		if serveErr != nil {
			x.ui.Status("Disconnected: " + serveErr.Error())
		}
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return
		}
		backoff = min(backoff*2, 60*time.Second)
	}
}

func (x *XMPP) pingLoop(ctx context.Context, sess *xmpp.Session) {
	tk := time.NewTicker(45 * time.Second)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			err := ping.Send(pctx, sess, sess.RemoteAddr())
			cancel()
			if err != nil && ctx.Err() == nil {
				_ = sess.Close()
				return
			}
		}
	}
}

func (x *XMPP) bootstrapSession(ctx context.Context, sess *xmpp.Session) {
	// 1. Ensure OMEMO identity & prekeys exist.
	if err := x.omemo.EnsureIdentity(); err != nil {
		x.ui.Status("OMEMO init error: " + err.Error())
	}

	// 2. Send initial available presence.
	_ = sess.Send(ctx, stanza.Presence{}.Wrap(nil))

	// 3. Enable Message Carbons (XEP-0280).
	cctx, ccancel := context.WithTimeout(ctx, 10*time.Second)
	_ = carbons.Enable(cctx, sess)
	ccancel()

	// 4. Fetch Roster (RFC 6121).
	rctx, rcancel := context.WithTimeout(ctx, 15*time.Second)
	x.fetchRoster(rctx, sess)
	rcancel()

	// 5. Discover HTTP File Upload service (XEP-0363).
	uctx, ucancel := context.WithTimeout(ctx, 15*time.Second)
	x.discoverUploadService(uctx, sess)
	ucancel()

	// 6. Publish our OMEMO bundle & device list via PEP.
	octx, ocancel := context.WithTimeout(ctx, 20*time.Second)
	x.publishOMEMO(octx, sess)
	ocancel()

	// 7. Catch up missed messages from MAM (XEP-0313).
	mctx, mcancel := context.WithTimeout(ctx, 45*time.Second)
	x.syncMAM(mctx, sess)
	mcancel()

	if x.avatars != nil {
		x.avatars.RetryFailed()
	}
}

func (x *XMPP) fetchRoster(ctx context.Context, sess *xmpp.Session) {
	iter := roster.Fetch(ctx, sess)
	defer iter.Close()
	for iter.Next() {
		item := iter.Item()
		j := bareJID(item.JID.String())
		if j == "" {
			continue
		}
		x.store.UpsertContact(StoredContact{
			JID:          j,
			Name:         item.Name,
			Subscription: item.Subscription,
		})
		if item.Name != "" {
			x.store.SetChatName(j, item.Name)
		}
	}
	x.ui.Changed("*contacts")
}

func (x *XMPP) discoverUploadService(ctx context.Context, sess *xmpp.Session) {
	domain := sess.RemoteAddr()
	iter := disco.FetchItems(ctx, items.Item{JID: domain}, sess)
	var candidates []jid.JID
	for iter.Next() {
		candidates = append(candidates, iter.Item().JID)
	}
	_ = iter.Close()

	for _, c := range candidates {
		ictx, cancel := context.WithTimeout(ctx, 6*time.Second)
		info, err := disco.GetInfo(ictx, "", c, sess)
		cancel()
		if err != nil {
			continue
		}
		for _, f := range info.Features {
			if f.Var == upload.NS {
				x.mu.Lock()
				x.uploadHost = c
				x.mu.Unlock()
				return
			}
		}
	}
}

func (x *XMPP) publishOMEMO(ctx context.Context, sess *xmpp.Session) {
	if !x.omemo.HasIdentity() {
		return
	}
	// Publish bundle first so contacts fetching our device ID immediately find it.
	bundleXML, err := BuildOwnOMEMOBundleXML(x.omemo)
	if err == nil {
		if raw, err := xml.Marshal(bundleXML); err == nil {
			dec := xml.NewDecoder(bytes.NewReader(raw))
			_, _ = pubsub.Publish(ctx, sess, omemoBundleNode(x.omemo.DeviceID()), "current", dec)
		}
	}

	// Fetch existing own device list and merge our deviceID.
	ownDevices := x.fetchDeviceList(ctx, sess, x.accountJID.Bare())
	myID := x.omemo.DeviceID()
	found := false
	for _, id := range ownDevices {
		if id == myID {
			found = true
			break
		}
	}
	if !found {
		ownDevices = append(ownDevices, myID)
		dl := xmlOMEMODeviceList{}
		for _, id := range ownDevices {
			dl.Devices = append(dl.Devices, xmlOMEMODevice{ID: id})
		}
		if raw, err := xml.Marshal(dl); err == nil {
			dec := xml.NewDecoder(bytes.NewReader(raw))
			_, _ = pubsub.Publish(ctx, sess, nsOMEMODeviceList, "current", dec)
		}
	}
	x.omemo.SetDevices(x.ownJID(), ownDevices)
}

func (x *XMPP) fetchDeviceList(ctx context.Context, sess *xmpp.Session, target jid.JID) []uint32 {
	iq := stanza.IQ{Type: stanza.GetIQ, To: target.Bare()}
	iter := pubsub.FetchIQ(ctx, iq, sess, pubsub.Query{Node: nsOMEMODeviceList, MaxItems: 1})
	defer iter.Close()
	var ids []uint32
	for iter.Next() {
		_, r := iter.Item()
		var dl xmlOMEMODeviceList
		if xml.NewTokenDecoder(r).Decode(&dl) == nil {
			for _, d := range dl.Devices {
				if d.ID != 0 {
					ids = append(ids, d.ID)
				}
			}
		}
	}
	if len(ids) > 0 {
		x.omemo.SetDevices(target.Bare().String(), ids)
	}
	return ids
}

func (x *XMPP) fetchBundle(ctx context.Context, sess *xmpp.Session, target jid.JID, deviceID uint32) (*OMEMOBundle, error) {
	iq := stanza.IQ{Type: stanza.GetIQ, To: target.Bare()}
	iter := pubsub.FetchIQ(ctx, iq, sess, pubsub.Query{Node: omemoBundleNode(deviceID), MaxItems: 1})
	defer iter.Close()
	for iter.Next() {
		_, r := iter.Item()
		var xb xmlOMEMOBundle
		if err := xml.NewTokenDecoder(r).Decode(&xb); err == nil {
			return ParseOMEMOBundle(deviceID, xb)
		}
	}
	if err := iter.Err(); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("no OMEMO bundle for %s/%d", target.Bare(), deviceID)
}

func (x *XMPP) syncMAM(ctx context.Context, sess *xmpp.Session) {
	st := x.store.GetMAMState("")
	q := history.Query{Limit: 100}
	if st.LastID != "" {
		q.AfterID = st.LastID
	} else {
		// On a brand-new database without Gajim import, pull the last 14 days.
		q.Start = time.Now().Add(-14 * 24 * time.Hour)
	}
	for page := 0; page < 10; page++ {
		res, err := history.Fetch(ctx, q, jid.JID{}, sess)
		if err != nil {
			return
		}
		if res.Set.Last != "" {
			x.store.SetMAMState("", res.Set.Last, time.Now().Unix())
			q.AfterID = res.Set.Last
			q.Start = time.Time{}
		}
		if res.Complete || res.Set.Last == "" {
			return
		}
	}
}

// ---- Incoming Stanza Handling ----

func (x *XMPP) handleStanza(ctx context.Context, t xmlstream.TokenReadEncoder, start *xml.StartElement) error {
	switch start.Name.Local {
	case "iq":
		return x.handleIQ(t, start)
	case "presence":
		return x.handlePresence(t, start)
	case "message":
		return x.handleMessage(ctx, t, start)
	}
	return nil
}

func (x *XMPP) handleIQ(t xmlstream.TokenReadEncoder, start *xml.StartElement) error {
	iq, err := stanza.NewIQ(*start)
	if err != nil {
		return nil
	}
	if iq.Type != stanza.GetIQ && iq.Type != stanza.SetIQ {
		return nil
	}
	// Read inner child element to check for XEP-0199 ping or disco#info.
	inner := xmlstream.Inner(t)
	tok, err := inner.Token()
	if err != nil {
		return nil
	}
	se, ok := tok.(xml.StartElement)
	if !ok {
		return nil
	}
	switch {
	case se.Name.Space == nsPing && se.Name.Local == "ping":
		_, _ = xmlstream.Copy(t, iq.Result(nil))
		return nil
	case se.Name.Space == nsDiscoInfo && se.Name.Local == "query":
		// Advertise PEP +notify features so servers push OMEMO device lists and avatar updates.
		type feat struct {
			XMLName xml.Name `xml:"feature"`
			Var     string   `xml:"var,attr"`
		}
		type ident struct {
			XMLName  xml.Name `xml:"identity"`
			Category string   `xml:"category,attr"`
			Type     string   `xml:"type,attr"`
			Name     string   `xml:"name,attr"`
		}
		type discoResp struct {
			XMLName  xml.Name `xml:"http://jabber.org/protocol/disco#info query"`
			Identity ident
			Features []feat
		}
		resp := discoResp{
			Identity: ident{Category: "client", Type: "pc", Name: "Stanza"},
			Features: []feat{
				{Var: nsDiscoInfo},
				{Var: nsPing},
				{Var: nsReceipts},
				{Var: nsChatMarkers},
				{Var: nsChatStates},
				{Var: nsCorrection},
				{Var: nsReactions},
				{Var: nsReply},
				{Var: nsRetract1},
				{Var: nsOOB},
				{Var: nsOMEMODeviceList + "+notify"},
				{Var: nsAvatarMeta + "+notify"},
			},
		}
		if raw, err := xml.Marshal(resp); err == nil {
			_, _ = xmlstream.Copy(t, iq.Result(xml.NewDecoder(bytes.NewReader(raw))))
			return nil
		}
	}
	return stanza.Error{Type: stanza.Cancel, Condition: stanza.ServiceUnavailable}
}

type xmlPresencePayload struct {
	Show   string `xml:"show"`
	Status string `xml:"status"`
	VCardX *struct {
		Photo string `xml:"photo"`
	} `xml:"vcard-temp:x:update x"`
}

func (x *XMPP) handlePresence(t xmlstream.TokenReadEncoder, start *xml.StartElement) error {
	p, err := stanza.NewPresence(*start)
	if err != nil {
		return nil
	}
	var payload xmlPresencePayload
	_ = xml.NewTokenDecoder(t).DecodeElement(&payload, start)

	fromBare := bareJID(p.From.String())
	if fromBare == "" || fromBare == x.ownJID() {
		return nil
	}
	res := p.From.Resourcepart()

	switch p.Type {
	case stanza.SubscribePresence:
		// Auto-approve subscription requests from existing contacts/chats.
		if _, ok := x.store.Contact(fromBare); ok {
			go func(to jid.JID) {
				if s := x.session(); s != nil {
					_ = s.Send(context.Background(), stanza.Presence{To: to, Type: stanza.SubscribedPresence}.Wrap(nil))
				}
			}(p.From.Bare())
		}
	case stanza.UnavailablePresence:
		x.mu.Lock()
		if m := x.presence[fromBare]; m != nil {
			delete(m, res)
			if len(m) == 0 {
				delete(x.presence, fromBare)
			}
		}
		x.mu.Unlock()
		x.ui.PresenceChanged(fromBare)
	case "":
		x.mu.Lock()
		if x.presence[fromBare] == nil {
			x.presence[fromBare] = map[string]presenceInfo{}
		}
		x.presence[fromBare][res] = presenceInfo{show: payload.Show, status: payload.Status}
		x.mu.Unlock()
		x.ui.PresenceChanged(fromBare)
		if payload.VCardX != nil && payload.VCardX.Photo != "" {
			ct, _ := x.store.Contact(fromBare)
			if ct.AvatarHash != payload.VCardX.Photo {
				x.store.UpsertContact(StoredContact{JID: fromBare, AvatarHash: payload.VCardX.Photo})
				if x.avatars != nil {
					x.avatars.Invalidate(fromBare)
				}
			}
		}
	}
	return nil
}

// Decoded incoming <message> structure covering Carbons, MAM, PEP, OMEMO, and rich actions.
type xmlMessageFull struct {
	XMLName xml.Name `xml:"message"`
	ID      string   `xml:"id,attr"`
	From    string   `xml:"from,attr"`
	To      string   `xml:"to,attr"`
	Type    string   `xml:"type,attr"`

	Body      string             `xml:"body"`
	Encrypted *xmlOMEMOEncrypted `xml:"eu.siacs.conversations.axolotl encrypted"`
	OriginID  *struct {
		ID string `xml:"id,attr"`
	} `xml:"urn:xmpp:sid:0 origin-id"`
	StanzaIDs []struct {
		ID string `xml:"id,attr"`
		By string `xml:"by,attr"`
	} `xml:"urn:xmpp:sid:0 stanza-id"`
	OOB *struct {
		URL  string `xml:"url"`
		Desc string `xml:"desc"`
	} `xml:"jabber:x:oob x"`
	Replace *struct {
		ID string `xml:"id,attr"`
	} `xml:"urn:xmpp:message-correct:0 replace"`
	Reply *struct {
		ID string `xml:"id,attr"`
		To string `xml:"to,attr"`
	} `xml:"urn:xmpp:reply:0 reply"`
	Reactions *struct {
		ID    string   `xml:"id,attr"`
		Items []string `xml:"reaction"`
	} `xml:"urn:xmpp:reactions:0 reactions"`
	Retract1 *struct {
		ID string `xml:"id,attr"`
	} `xml:"urn:xmpp:message-retract:1 retract"`
	Retract0 *struct {
		ID string `xml:"id,attr"`
	} `xml:"urn:xmpp:message-retract:0 retract"`
	ReceiptReq *struct{} `xml:"urn:xmpp:receipts request"`
	ReceiptAck *struct {
		ID string `xml:"id,attr"`
	} `xml:"urn:xmpp:receipts received"`
	Displayed *struct {
		ID string `xml:"id,attr"`
	} `xml:"urn:xmpp:chat-markers:0 displayed"`
	Composing *struct{} `xml:"http://jabber.org/protocol/chatstates composing"`
	Paused    *struct{} `xml:"http://jabber.org/protocol/chatstates paused"`
	Active    *struct{} `xml:"http://jabber.org/protocol/chatstates active"`
	Inactive  *struct{} `xml:"http://jabber.org/protocol/chatstates inactive"`
	Gone      *struct{} `xml:"http://jabber.org/protocol/chatstates gone"`
	Delay     *struct {
		Stamp string `xml:"stamp,attr"`
	} `xml:"urn:xmpp:delay delay"`

	// Carbons (XEP-0280)
	CarbonReceived *struct {
		Forwarded *xmlForwarded `xml:"urn:xmpp:forward:0 forwarded"`
	} `xml:"urn:xmpp:carbons:2 received"`
	CarbonSent *struct {
		Forwarded *xmlForwarded `xml:"urn:xmpp:forward:0 forwarded"`
	} `xml:"urn:xmpp:carbons:2 sent"`

	// MAM (XEP-0313)
	MAMResult *struct {
		ID        string        `xml:"id,attr"`
		QueryID   string        `xml:"queryid,attr"`
		Forwarded *xmlForwarded `xml:"urn:xmpp:forward:0 forwarded"`
	} `xml:"urn:xmpp:mam:2 result"`

	// PEP Event (XEP-0163)
	Event *struct {
		Items *struct {
			Node  string `xml:"node,attr"`
			Items []struct {
				ID         string              `xml:"id,attr"`
				DeviceList *xmlOMEMODeviceList `xml:"eu.siacs.conversations.axolotl list"`
				AvatarMeta *struct {
					Info []struct {
						ID string `xml:"id,attr"`
					} `xml:"info"`
				} `xml:"urn:xmpp:avatar:metadata metadata"`
			} `xml:"item"`
		} `xml:"items"`
	} `xml:"http://jabber.org/protocol/pubsub#event event"`
}

type xmlForwarded struct {
	Delay *struct {
		Stamp string `xml:"stamp,attr"`
	} `xml:"urn:xmpp:delay delay"`
	Message *xmlMessageFull `xml:"jabber:client message"`
}

func (x *XMPP) handleMessage(ctx context.Context, t xmlstream.TokenReadEncoder, start *xml.StartElement) error {
	var msg xmlMessageFull
	if err := xml.NewTokenDecoder(t).DecodeElement(&msg, start); err != nil {
		return nil
	}
	// Dispatch async so we never hold Serve's stream lock during DB/crypto/reply work.
	go x.processMessage(ctx, &msg, "", 0, false, false)
	return nil
}

func (x *XMPP) processMessage(ctx context.Context, m *xmlMessageFull, mamID string, overrideTS int64, fromMAM, fromCarbon bool) {
	// 1. Handle PEP events (OMEMO device list / Avatar updates).
	if m.Event != nil && m.Event.Items != nil {
		from := bareJID(m.From)
		if from == "" {
			from = x.ownJID()
		}
		switch m.Event.Items.Node {
		case nsOMEMODeviceList:
			for _, it := range m.Event.Items.Items {
				if it.DeviceList != nil {
					var ids []uint32
					for _, d := range it.DeviceList.Devices {
						if d.ID != 0 {
							ids = append(ids, d.ID)
						}
					}
					x.omemo.SetDevices(from, ids)
					if from == x.ownJID() {
						// Ensure our device ID stays in our own device list.
						myID := x.omemo.DeviceID()
						has := false
						for _, id := range ids {
							if id == myID {
								has = true
								break
							}
						}
						if !has && myID != 0 {
							if s := x.session(); s != nil {
								go x.publishOMEMO(context.Background(), s)
							}
						}
					}
				}
			}
		case nsAvatarMeta:
			for _, it := range m.Event.Items.Items {
				if it.AvatarMeta != nil && len(it.AvatarMeta.Info) > 0 {
					hash := it.AvatarMeta.Info[0].ID
					ct, _ := x.store.Contact(from)
					if hash != "" && ct.AvatarHash != hash {
						x.store.UpsertContact(StoredContact{JID: from, AvatarHash: hash})
						if x.avatars != nil {
							x.avatars.Invalidate(from)
						}
					}
				}
			}
		}
		return
	}

	// 2. Unwrap MAM archive results.
	if m.MAMResult != nil && m.MAMResult.Forwarded != nil && m.MAMResult.Forwarded.Message != nil {
		ts := parseDelayTS(m.MAMResult.Forwarded.Delay)
		x.processMessage(ctx, m.MAMResult.Forwarded.Message, m.MAMResult.ID, ts, true, false)
		return
	}

	// 3. Unwrap Carbons (only trust carbons addressed from our own bare JID).
	if bareJID(m.From) == x.ownJID() || m.From == "" {
		if m.CarbonReceived != nil && m.CarbonReceived.Forwarded != nil && m.CarbonReceived.Forwarded.Message != nil {
			ts := parseDelayTS(m.CarbonReceived.Forwarded.Delay)
			x.processMessage(ctx, m.CarbonReceived.Forwarded.Message, "", ts, false, true)
			return
		}
		if m.CarbonSent != nil && m.CarbonSent.Forwarded != nil && m.CarbonSent.Forwarded.Message != nil {
			ts := parseDelayTS(m.CarbonSent.Forwarded.Delay)
			x.processMessage(ctx, m.CarbonSent.Forwarded.Message, "", ts, false, true)
			return
		}
	}

	if m.Type == "error" || m.Type == "groupchat" {
		return
	}

	own := x.ownJID()
	fromBare := bareJID(m.From)
	toBare := bareJID(m.To)
	fromMe := fromBare == own
	chat := fromBare
	if fromMe {
		chat = toBare
	}
	if chat == "" {
		return
	}

	// Chat states (typing indicators) — live only.
	if !fromMAM && !fromMe {
		switch {
		case m.Composing != nil:
			x.mu.Lock()
			x.typing[chat] = time.Now().Add(12 * time.Second)
			x.mu.Unlock()
			x.ui.PresenceChanged(chat)
		case m.Paused != nil || m.Active != nil || m.Inactive != nil || m.Gone != nil:
			x.mu.Lock()
			_, had := x.typing[chat]
			delete(x.typing, chat)
			x.mu.Unlock()
			if had {
				x.ui.PresenceChanged(chat)
			}
		}
	}

	// Delivery receipt (XEP-0184).
	if m.ReceiptAck != nil && m.ReceiptAck.ID != "" && !fromMe {
		x.store.SetStatus(chat, []string{m.ReceiptAck.ID}, StatusDelivered)
		x.ui.Changed(chat)
	}

	// Displayed marker (XEP-0333).
	if m.Displayed != nil && m.Displayed.ID != "" && !fromMe {
		if x.store.MarkStatusUpTo(chat, m.Displayed.ID, StatusRead) {
			x.ui.Changed(chat)
		}
	}

	// Reactions (XEP-0444).
	if m.Reactions != nil && m.Reactions.ID != "" {
		sender := fromBare
		if fromMe {
			sender = own
		}
		emoji := ""
		if len(m.Reactions.Items) > 0 {
			emoji = strings.TrimSpace(m.Reactions.Items[0])
		}
		if x.store.SetReaction(chat, m.Reactions.ID, sender, emoji) {
			x.ui.Changed(chat)
		}
		return
	}

	// Retraction (XEP-0424).
	retractID := ""
	if m.Retract1 != nil {
		retractID = m.Retract1.ID
	} else if m.Retract0 != nil {
		retractID = m.Retract0.ID
	}
	if retractID != "" {
		if x.store.DeleteMessage(chat, retractID) {
			x.ui.Changed(chat)
		}
		return
	}

	// Decrypt OMEMO payload if present.
	text := m.Body
	encrypted := false
	if m.Encrypted != nil {
		encrypted = true
		parsed, err := ParseOMEMOEncrypted(*m.Encrypted)
		if err != nil {
			return
		}
		plain, isKeyTransport, err := x.omemo.DecryptOMEMO(ctx, fromBare, parsed)
		if err != nil {
			// Old MAM messages encrypted before our device existed or already ratcheted
			// are expected to fail decryption; don't spam error bubbles for MAM.
			if fromMAM {
				return
			}
			// For live messages addressed to us that failed, send KeyTransport heal.
			if !fromMe && parsed.SID != 0 {
				go x.healOMEMOSession(fromBare, parsed.SID)
			}
			return
		}
		if isKeyTransport {
			return
		}
		text = plain
		// Replenish prekeys if one was consumed.
		go x.replenishPreKeysIfNeeded()
	}

	if text == "" && (m.OOB == nil || m.OOB.URL == "") {
		return
	}

	ts := overrideTS
	if ts == 0 && m.Delay != nil {
		ts = parseDelayTS(&struct {
			Stamp string `xml:"stamp,attr"`
		}{Stamp: m.Delay.Stamp})
	}
	if ts == 0 {
		ts = time.Now().Unix()
	}

	// Message correction / edit (XEP-0308).
	if m.Replace != nil && m.Replace.ID != "" {
		if x.store.EditMessage(chat, m.Replace.ID, text, ts) {
			x.ui.Changed(chat)
			return
		}
	}

	// Determine canonical ID & server stanza-id.
	canonicalID := m.ID
	if m.OriginID != nil && m.OriginID.ID != "" {
		canonicalID = m.OriginID.ID
	}
	stanzaID := mamID
	if stanzaID == "" {
		for _, sid := range m.StanzaIDs {
			if bareJID(sid.By) == own || stanzaID == "" {
				stanzaID = sid.ID
			}
		}
	}
	if canonicalID == "" {
		canonicalID = stanzaID
	}
	if canonicalID == "" {
		canonicalID = uuid.NewString()
	}

	// Detect OOB / aesgcm media URL.
	attURL := ""
	if m.OOB != nil && m.OOB.URL != "" {
		attURL = strings.TrimSpace(m.OOB.URL)
	} else if trimmed := strings.TrimSpace(text); strings.HasPrefix(strings.ToLower(trimmed), "aesgcm://") && !strings.ContainsAny(trimmed, " \t\n") {
		attURL = trimmed
	}

	msg := Msg{
		ID:       canonicalID,
		StanzaID: stanzaID,
		Chat:     chat,
		SentTS:   ts * 1000,
		Sender:   fromBare,
		FromMe:   fromMe,
		TS:       ts,
		Text:     text,
		Status:   StatusSent,
		Meta: MsgMeta{
			Encrypted: encrypted,
		},
	}
	if !fromMe {
		msg.SenderName = x.DisplayName(fromBare)
	}

	// Reply (XEP-0461).
	if m.Reply != nil && m.Reply.ID != "" {
		msg.QuoteID = m.Reply.ID
		msg.QuoteSender = bareJID(m.Reply.To)
		if orig, ok := x.store.Message(chat, m.Reply.ID); ok {
			if msg.QuoteSender == "" {
				msg.QuoteSender = orig.Sender
			}
			msg.QuoteText = orig.Text
		}
		msg.Text = stripReplyFallback(msg.Text)
	}

	if attURL != "" {
		fname := fileNameFromURL(attURL)
		mt := mimeFromName(fname)
		msg.Meta.Attachment = &AttachmentMeta{
			URL:       attURL,
			Mime:      mt,
			FileName:  fname,
			Encrypted: strings.HasPrefix(strings.ToLower(attURL), "aesgcm://"),
		}
		msg.Kind = kindForMime(mt, fname)
		if strings.TrimSpace(msg.Text) == attURL {
			if msg.Kind == "document" && fname != "" {
				msg.Text = "📄 " + fname
			} else {
				msg.Text = ""
			}
		}
	}

	countUnread := !fromMAM && !fromMe
	isNew := x.store.AddMessage(msg, countUnread)
	if stanzaID != "" {
		x.store.SetMAMState(chat, stanzaID, ts)
		x.store.SetMAMState("", stanzaID, ts)
	}
	if !isNew {
		return
	}

	// Clear typing indicator on message arrival.
	if !fromMe {
		x.mu.Lock()
		delete(x.typing, chat)
		x.mu.Unlock()
	}

	// Send XEP-0184 delivery receipt if requested on live incoming messages.
	if !fromMAM && !fromCarbon && !fromMe && m.ReceiptReq != nil && m.ID != "" {
		go x.sendDeliveryReceipt(chat, m.ID)
	}

	x.ui.Changed(chat)
	if !fromMAM && !fromMe {
		x.ui.Incoming(msg)
	}
}

func parseDelayTS(d *struct {
	Stamp string `xml:"stamp,attr"`
}) int64 {
	if d == nil || d.Stamp == "" {
		return 0
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05Z"} {
		if t, err := time.Parse(layout, d.Stamp); err == nil {
			return t.Unix()
		}
	}
	return 0
}

func (x *XMPP) replenishPreKeysIfNeeded() {
	pks, err := x.omemo.AllPreKeys()
	if err != nil || len(pks) >= 50 {
		return
	}
	if x.omemo.EnsurePreKeys(100) == nil {
		if s := x.session(); s != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			x.publishOMEMO(ctx, s)
		}
	}
}

func (x *XMPP) healOMEMOSession(senderJID string, sid uint32) {
	s := x.session()
	if s == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	to, err := jid.Parse(senderJID)
	if err != nil {
		return
	}
	bundle, err := x.fetchBundle(ctx, s, to, sid)
	if err != nil {
		return
	}
	if err := x.omemo.BuildSessionFromBundle(ctx, senderJID, bundle); err != nil {
		return
	}
	enc, err := x.omemo.EncryptForDevices(ctx, "", []struct {
		JID      string
		DeviceID uint32
	}{{JID: senderJID, DeviceID: sid}})
	if err != nil {
		return
	}
	_ = x.sendRawStanza(ctx, s, to, uuid.NewString(), "", enc, nil)
}

// ---- Outbound Messaging & Actions ----

func (x *XMPP) ensureOMEMOSessions(ctx context.Context, sess *xmpp.Session, chat string) []struct {
	JID      string
	DeviceID uint32
} {
	own := x.ownJID()
	myID := x.omemo.DeviceID()
	type tgt struct {
		JID      string
		DeviceID uint32
	}
	collect := func(target string) []tgt {
		devs := x.omemo.ActiveDevices(target)
		if len(devs) == 0 {
			if j, err := jid.Parse(target); err == nil {
				devs = x.fetchDeviceList(ctx, sess, j)
			}
		}
		var out []tgt
		for _, id := range devs {
			if target == own && id == myID {
				continue
			}
			addr := protocol.NewSignalAddress(target, id)
			has, _ := x.omemo.ContainsSession(ctx, addr)
			if !has {
				if j, err := jid.Parse(target); err == nil {
					if b, err := x.fetchBundle(ctx, sess, j, id); err == nil {
						_ = x.omemo.BuildSessionFromBundle(ctx, target, b)
					}
				}
			}
			out = append(out, tgt{JID: target, DeviceID: id})
		}
		return out
	}

	var targets []struct {
		JID      string
		DeviceID uint32
	}
	for _, t := range collect(chat) {
		targets = append(targets, struct {
			JID      string
			DeviceID uint32
		}{JID: t.JID, DeviceID: t.DeviceID})
	}
	if chat != own {
		for _, t := range collect(own) {
			targets = append(targets, struct {
				JID      string
				DeviceID uint32
			}{JID: t.JID, DeviceID: t.DeviceID})
		}
	}
	return targets
}

func (x *XMPP) sendRawStanza(ctx context.Context, sess *xmpp.Session, to jid.JID, msgID, plainBody string, enc *OMEMOEncrypted, extras []any) error {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, `<message xmlns="jabber:client" type="chat" to="%s" id="%s">`, escapeAttr(to.Bare().String()), escapeAttr(msgID))
	fmt.Fprintf(&buf, `<origin-id xmlns="%s" id="%s"/>`, nsSID, escapeAttr(msgID))
	if enc != nil {
		raw, err := xml.Marshal(enc.ToXML())
		if err != nil {
			return err
		}
		buf.Write(raw)
		fmt.Fprintf(&buf, `<encryption xmlns="%s" namespace="%s" name="OMEMO"/>`, nsEME, nsOMEMO)
		fmt.Fprintf(&buf, `<store xmlns="%s"/>`, nsHints)
	} else if plainBody != "" {
		buf.WriteString(`<body>`)
		_ = xml.EscapeText(&buf, []byte(plainBody))
		buf.WriteString(`</body>`)
	}
	for _, ex := range extras {
		if s, ok := ex.(string); ok {
			buf.WriteString(s)
		} else if raw, err := xml.Marshal(ex); err == nil {
			buf.Write(raw)
		}
	}
	buf.WriteString(`</message>`)
	return sess.Send(ctx, xml.NewDecoder(&buf))
}

func escapeAttr(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func (x *XMPP) SendText(chat, text, replyToID string, _ bool) error {
	sess := x.session()
	if sess == nil {
		return errors.New("not connected")
	}
	chat = bareJID(chat)
	to, err := jid.Parse(chat)
	if err != nil {
		return err
	}
	text = normalizeMarkup(text)
	id := uuid.NewString()
	now := time.Now().Unix()

	var extras []any
	extras = append(extras,
		fmt.Sprintf(`<request xmlns="%s"/>`, nsReceipts),
		fmt.Sprintf(`<markable xmlns="%s"/>`, nsChatMarkers),
		fmt.Sprintf(`<active xmlns="%s"/>`, nsChatStates),
	)

	var quoteSender, quoteText string
	wireText := text
	if replyToID != "" {
		if orig, ok := x.store.Message(chat, replyToID); ok {
			quoteSender = orig.Sender
			quoteText = orig.Text
			targetRef := orig.ID
			if orig.StanzaID != "" {
				targetRef = orig.StanzaID
			}
			extras = append(extras, fmt.Sprintf(`<reply xmlns="%s" to="%s" id="%s"/>`, nsReply, escapeAttr(orig.Sender), escapeAttr(targetRef)))
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var enc *OMEMOEncrypted
	encrypted := x.store.Encrypted(chat)
	if encrypted {
		targets := x.ensureOMEMOSessions(ctx, sess, chat)
		enc, err = x.omemo.EncryptForDevices(ctx, wireText, targets)
		if err != nil {
			return fmt.Errorf("OMEMO encrypt: %w", err)
		}
	}

	if err := x.sendRawStanza(ctx, sess, to, id, wireText, enc, extras); err != nil {
		return err
	}

	m := Msg{
		ID:          id,
		Chat:        chat,
		SentTS:      time.Now().UnixMilli(),
		Sender:      x.ownJID(),
		FromMe:      true,
		TS:          now,
		Text:        text,
		Status:      StatusSent,
		QuoteID:     replyToID,
		QuoteSender: quoteSender,
		QuoteText:   quoteText,
		Meta:        MsgMeta{Encrypted: encrypted},
	}
	x.store.AddMessage(m, false)
	x.ui.Changed(chat)
	return nil
}

func (x *XMPP) SendFile(chat, path, caption, replyToID string) error {
	sess := x.session()
	if sess == nil {
		return errors.New("not connected")
	}
	x.mu.RLock()
	upHost := x.uploadHost
	x.mu.RUnlock()
	if upHost.Domainpart() == "" {
		dctx, dcancel := context.WithTimeout(context.Background(), 10*time.Second)
		x.discoverUploadService(dctx, sess)
		dcancel()
		x.mu.RLock()
		upHost = x.uploadHost
		x.mu.RUnlock()
		if upHost.Domainpart() == "" {
			return errors.New("server does not advertise HTTP File Upload (XEP-0363)")
		}
	}
	chat = bareJID(chat)
	to, err := jid.Parse(chat)
	if err != nil {
		return err
	}
	plainBytes, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	fname := filepath.Base(path)
	mt := mimeFromName(fname)
	if mt == "application/octet-stream" {
		mt = http.DetectContentType(plainBytes)
		mt, _, _ = strings.Cut(mt, ";")
	}

	encrypted := x.store.Encrypted(chat)
	uploadBytes := plainBytes
	uploadMime := mt
	var iv, key []byte
	if encrypted {
		uploadBytes, iv, key, err = EncryptAESGCM(plainBytes)
		if err != nil {
			return err
		}
		uploadMime = "application/octet-stream"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	slot, err := upload.GetSlot(ctx, upload.File{
		Name: fname,
		Size: len(uploadBytes),
		Type: uploadMime,
	}, upHost, sess)
	if err != nil {
		return fmt.Errorf("request upload slot: %w", err)
	}
	req, err := buildUploadPutRequest(ctx, slot, uploadBytes, uploadMime)
	if err != nil {
		return err
	}
	resp, err := x.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("upload file: %w", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("upload failed: HTTP %d", resp.StatusCode)
	}

	shareURL := slot.GetURL.String()
	if encrypted {
		shareURL, err = MakeAESGCMURL(shareURL, iv, key)
		if err != nil {
			return err
		}
	}

	id := uuid.NewString()
	var extras []any
	extras = append(extras,
		fmt.Sprintf(`<x xmlns="%s"><url>%s</url></x>`, nsOOB, escapeAttr(shareURL)),
		fmt.Sprintf(`<request xmlns="%s"/>`, nsReceipts),
		fmt.Sprintf(`<markable xmlns="%s"/>`, nsChatMarkers),
	)
	var enc *OMEMOEncrypted
	if encrypted {
		targets := x.ensureOMEMOSessions(ctx, sess, chat)
		enc, err = x.omemo.EncryptForDevices(ctx, shareURL, targets)
		if err != nil {
			return fmt.Errorf("OMEMO encrypt: %w", err)
		}
	}
	if err := x.sendRawStanza(ctx, sess, to, id, shareURL, enc, extras); err != nil {
		return err
	}

	localCopy := x.mediaPath(id, mt, fname)
	_ = os.WriteFile(localCopy, plainBytes, 0o600)

	kind := kindForMime(mt, fname)
	dispText := caption
	if kind == "document" && dispText == "" {
		dispText = "📄 " + fname
	}
	m := Msg{
		ID:     id,
		Chat:   chat,
		SentTS: time.Now().UnixMilli(),
		Sender: x.ownJID(),
		FromMe: true,
		TS:     time.Now().Unix(),
		Text:   dispText,
		Kind:   kind,
		Media:  localCopy,
		Status: StatusSent,
		Meta: MsgMeta{
			Encrypted: encrypted,
			Attachment: &AttachmentMeta{
				URL:       shareURL,
				Mime:      mt,
				FileName:  fname,
				Size:      uint64(len(plainBytes)),
				Encrypted: encrypted,
			},
		},
	}
	x.store.AddMessage(m, false)
	x.ui.Changed(chat)

	// If the user typed a caption alongside the file, send it as a follow-up text message.
	if caption != "" {
		_ = x.SendText(chat, caption, replyToID, false)
	}
	return nil
}

func buildUploadPutRequest(ctx context.Context, slot upload.Slot, data []byte, contentType string) (*http.Request, error) {
	if slot.PutURL == nil || slot.GetURL == nil {
		return nil, errors.New("upload server returned an incomplete slot")
	}
	req, err := slot.Put(ctx, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	req.ContentLength = int64(len(data))
	req.Header.Set("Content-Type", contentType)
	return req, nil
}

func (x *XMPP) Edit(chat, id, newText string) error {
	sess := x.session()
	if sess == nil {
		return errors.New("not connected")
	}
	chat = bareJID(chat)
	to, err := jid.Parse(chat)
	if err != nil {
		return err
	}
	newText = normalizeMarkup(newText)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var enc *OMEMOEncrypted
	if x.store.Encrypted(chat) {
		targets := x.ensureOMEMOSessions(ctx, sess, chat)
		enc, err = x.omemo.EncryptForDevices(ctx, newText, targets)
		if err != nil {
			return err
		}
	}
	extras := []any{fmt.Sprintf(`<replace xmlns="%s" id="%s"/>`, nsCorrection, escapeAttr(id))}
	if err := x.sendRawStanza(ctx, sess, to, uuid.NewString(), newText, enc, extras); err != nil {
		return err
	}
	x.store.EditMessage(chat, id, newText, time.Now().Unix())
	x.ui.Changed(chat)
	return nil
}

func (x *XMPP) Revoke(chat, id string) error {
	sess := x.session()
	if sess == nil {
		return errors.New("not connected")
	}
	chat = bareJID(chat)
	to, err := jid.Parse(chat)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	extras := []any{
		fmt.Sprintf(`<retract xmlns="%s" id="%s"/>`, nsRetract1, escapeAttr(id)),
		fmt.Sprintf(`<store xmlns="%s"/>`, nsHints),
	}
	if err := x.sendRawStanza(ctx, sess, to, uuid.NewString(), "", nil, extras); err != nil {
		return err
	}
	x.store.DeleteMessage(chat, id)
	x.ui.Changed(chat)
	return nil
}

func (x *XMPP) React(chat, id, emoji string) error {
	sess := x.session()
	if sess == nil {
		return errors.New("not connected")
	}
	chat = bareJID(chat)
	to, err := jid.Parse(chat)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var reactXML string
	if emoji != "" {
		reactXML = fmt.Sprintf(`<reactions xmlns="%s" id="%s"><reaction>%s</reaction></reactions>`, nsReactions, escapeAttr(id), escapeAttr(emoji))
	} else {
		reactXML = fmt.Sprintf(`<reactions xmlns="%s" id="%s"/>`, nsReactions, escapeAttr(id))
	}
	extras := []any{reactXML, fmt.Sprintf(`<store xmlns="%s"/>`, nsHints)}
	if err := x.sendRawStanza(ctx, sess, to, uuid.NewString(), "", nil, extras); err != nil {
		return err
	}
	x.store.SetReaction(chat, id, x.ownJID(), emoji)
	x.ui.Changed(chat)
	return nil
}

func (x *XMPP) MarkRead(chat string) {
	chat = bareJID(chat)
	unread := x.store.TakeUnread(chat)
	if len(unread) == 0 {
		return
	}
	last := unread[len(unread)-1]
	targetID := last.ID
	if last.StanzaID != "" {
		targetID = last.StanzaID
	}
	go func() {
		sess := x.session()
		if sess == nil || targetID == "" {
			return
		}
		to, err := jid.Parse(chat)
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = x.sendRawStanza(ctx, sess, to, uuid.NewString(), "", nil, []any{
			fmt.Sprintf(`<displayed xmlns="%s" id="%s"/>`, nsChatMarkers, escapeAttr(targetID)),
		})
	}()
}

func (x *XMPP) sendDeliveryReceipt(chat, msgID string) {
	sess := x.session()
	if sess == nil {
		return
	}
	to, err := jid.Parse(chat)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = x.sendRawStanza(ctx, sess, to, uuid.NewString(), "", nil, []any{
		fmt.Sprintf(`<received xmlns="%s" id="%s"/>`, nsReceipts, escapeAttr(msgID)),
	})
}

func (x *XMPP) Typing(chat string) {
	chat = bareJID(chat)
	x.mu.Lock()
	if time.Since(x.lastTyping[chat]) < 4*time.Second {
		x.mu.Unlock()
		return
	}
	x.lastTyping[chat] = time.Now()
	sess := x.sess
	x.mu.Unlock()
	if sess == nil {
		return
	}
	to, err := jid.Parse(chat)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = x.sendRawStanza(ctx, sess, to, uuid.NewString(), "", nil, []any{
		fmt.Sprintf(`<composing xmlns="%s"/>`, nsChatStates),
		fmt.Sprintf(`<no-store xmlns="%s"/>`, nsHints),
	})
	cancel()
}

func (x *XMPP) Forward(srcChat, id string, dsts []string) error {
	m, ok := x.store.Message(srcChat, id)
	if !ok {
		return errors.New("message not found")
	}
	if m.Meta.Attachment != nil {
		p, err := x.DownloadMedia(srcChat, id)
		if err != nil {
			return err
		}
		for _, d := range dsts {
			if err := x.SendFile(d, p, m.Text, ""); err != nil {
				return err
			}
		}
		return nil
	}
	for _, d := range dsts {
		if err := x.SendText(d, m.Text, "", false); err != nil {
			return err
		}
	}
	return nil
}

func (x *XMPP) AddContact(jidStr string) error {
	j, err := jid.Parse(bareJID(jidStr))
	if err != nil {
		return err
	}
	bare := j.Bare().String()
	x.store.UpsertContact(StoredContact{JID: bare})
	x.store.UpsertChat(bare, "", time.Now().Unix(), -1)
	if sess := x.session(); sess != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = roster.Set(ctx, sess, roster.Item{JID: j.Bare()})
		_ = sess.Send(ctx, stanza.Presence{To: j.Bare(), Type: stanza.SubscribePresence}.Wrap(nil))
	}
	x.ui.Changed("*contacts")
	return nil
}

// ---- Chat settings ----

func (x *XMPP) SetPinned(chat string, v bool) error {
	x.store.SetPinned(chat, v)
	x.ui.Changed("")
	return nil
}

func (x *XMPP) SetArchived(chat string, v bool) error {
	x.store.SetArchived(chat, v)
	x.ui.Changed("")
	return nil
}

func (x *XMPP) SetMuted(chat string, d time.Duration) error {
	var until int64
	switch {
	case d < 0:
		until = -1
	case d > 0:
		until = time.Now().Add(d).Unix()
	}
	x.store.SetMuted(chat, until)
	x.ui.Changed("")
	return nil
}

func (x *XMPP) DeleteChat(chat string) error {
	_, media := x.store.RemoveChat(chat, time.Now().Unix(), false)
	for _, p := range media {
		if p != "" && !x.store.MediaInUse(p) {
			_ = os.Remove(p)
		}
	}
	x.ui.ChatRemoved(chat)
	return nil
}

// ---- Media download (https:// & aesgcm://) ----

func (x *XMPP) AutoDownload(chat, id string) {
	key := chat + "\x00" + id
	x.dlMu.Lock()
	if x.dlBusy[key] {
		x.dlMu.Unlock()
		return
	}
	x.dlBusy[key] = true
	x.dlMu.Unlock()
	go func() {
		x.dlSem <- struct{}{}
		defer func() {
			<-x.dlSem
			x.dlMu.Lock()
			delete(x.dlBusy, key)
			x.dlMu.Unlock()
		}()
		if p, err := x.DownloadMedia(chat, id); err == nil && p != "" {
			x.ui.Changed(chat)
		}
	}()
}

func (x *XMPP) DownloadMedia(chat, id string) (string, error) {
	m, ok := x.store.Message(chat, id)
	if !ok || m.Meta.Attachment == nil {
		return "", errors.New("no attachment")
	}
	att := m.Meta.Attachment
	if m.Media != "" && !strings.HasSuffix(m.Media, "_thumb.jpg") {
		if _, err := os.Stat(m.Media); err == nil {
			return m.Media, nil
		}
	}
	dst := x.mediaPath(id, att.Mime, att.FileName)
	if _, err := os.Stat(dst); err == nil {
		x.store.SetMedia(chat, id, dst)
		return dst, nil
	}
	if att.URL == "" {
		return "", errors.New("missing attachment URL")
	}

	dlURL := att.URL
	var iv, key []byte
	isAES := strings.HasPrefix(strings.ToLower(att.URL), "aesgcm://")
	if isAES {
		var err error
		dlURL, iv, key, err = ParseAESGCMURL(att.URL)
		if err != nil {
			return "", err
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := x.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 128<<20))
	if err != nil {
		return "", err
	}
	if isAES {
		raw, err = DecryptAESGCM(raw, iv, key)
		if err != nil {
			return "", fmt.Errorf("decrypt aesgcm: %w", err)
		}
	}
	if err := os.WriteFile(dst, raw, 0o600); err != nil {
		return "", err
	}
	x.store.SetMedia(chat, id, dst)
	return dst, nil
}

func (x *XMPP) QuoteThumb(chat string, m Msg, videoFrame func(local string) string) (string, bool) {
	if m.QuoteID == "" {
		return "", false
	}
	orig, ok := x.store.Message(chat, m.QuoteID)
	if !ok {
		return "", false
	}
	if orig.Kind == "image" && orig.Media != "" {
		return orig.Media, false
	}
	if orig.Kind == "video" {
		if mi, ok := x.MediaInfo(chat, orig.ID); ok && mi.Local != "" {
			return videoFrame(mi.Local), true
		}
	}
	return "", false
}

// ---- Avatars (XEP-0084 PEP + vcard-temp fallback) ----

func (x *XMPP) FetchAvatarBytes(ctx context.Context, jidStr string) (data []byte, notSet bool, err error) {
	sess := x.session()
	if sess == nil {
		return nil, false, errors.New("not connected")
	}
	target, err := jid.Parse(bareJID(jidStr))
	if err != nil {
		return nil, true, nil
	}

	// 1. Try PEP XEP-0084 avatar data.
	iq := stanza.IQ{Type: stanza.GetIQ, To: target.Bare()}
	iter := pubsub.FetchIQ(ctx, iq, sess, pubsub.Query{Node: nsAvatarData, MaxItems: 1})
	var b64 string
	for iter.Next() {
		_, r := iter.Item()
		var el struct {
			XMLName xml.Name `xml:"urn:xmpp:avatar:data data"`
			Body    string   `xml:",chardata"`
		}
		if xml.NewTokenDecoder(r).Decode(&el) == nil && strings.TrimSpace(el.Body) != "" {
			b64 = el.Body
			break
		}
	}
	_ = iter.Close()
	if b64 != "" {
		raw, err := decodeB64(b64)
		if err == nil && len(raw) > 0 {
			return raw, false, nil
		}
	}

	// 2. Fallback to vcard-temp.
	vReq := stanza.IQ{Type: stanza.GetIQ, To: target.Bare()}.Wrap(
		xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Space: nsVCard, Local: "vCard"}}),
	)
	resp, err := sess.SendIQ(ctx, vReq)
	if err != nil {
		return nil, true, nil
	}
	defer resp.Close()
	var vcardResp struct {
		VCard *struct {
			FN    string `xml:"FN"`
			Photo *struct {
				Binval string `xml:"BINVAL"`
			} `xml:"PHOTO"`
		} `xml:"vcard-temp vCard"`
	}
	if err := xml.NewTokenDecoder(resp).Decode(&vcardResp); err == nil && vcardResp.VCard != nil {
		if vcardResp.VCard.FN != "" {
			x.store.UpsertContact(StoredContact{JID: target.Bare().String(), Nick: vcardResp.VCard.FN})
		}
		if vcardResp.VCard.Photo != nil && strings.TrimSpace(vcardResp.VCard.Photo.Binval) != "" {
			if raw, err := decodeB64(vcardResp.VCard.Photo.Binval); err == nil && len(raw) > 0 {
				return raw, false, nil
			}
		}
	}
	return nil, true, nil
}

// ---- Display names, presence & info helpers ----

func (x *XMPP) DisplayName(jidStr string) string {
	j := bareJID(jidStr)
	if j == "" {
		return ""
	}
	if ct, ok := x.store.Contact(j); ok {
		if ct.Name != "" {
			return ct.Name
		}
		if ct.Nick != "" {
			return ct.Nick
		}
	}
	if n := x.store.ChatName(j); n != "" {
		return n
	}
	if local, _, ok := strings.Cut(j, "@"); ok && local != "" {
		return local
	}
	return j
}

func (x *XMPP) Subtitle(jidStr string) string {
	j := bareJID(jidStr)
	x.mu.RLock()
	pm := x.presence[j]
	x.mu.RUnlock()
	if len(pm) > 0 {
		best := "Online"
		rank := 0
		for _, pi := range pm {
			r, lbl := presenceRank(pi.show)
			if r > rank {
				rank, best = r, lbl
				if pi.status != "" {
					best += " · " + pi.status
				}
			}
		}
		return best
	}
	return j
}

func presenceRank(show string) (int, string) {
	switch show {
	case "", "chat":
		return 4, "Online"
	case "dnd":
		return 3, "Busy"
	case "away":
		return 2, "Away"
	case "xa":
		return 1, "Extended away"
	}
	return 4, "Online"
}

func (x *XMPP) PresenceText(jidStr string) (string, bool) {
	j := bareJID(jidStr)
	x.mu.RLock()
	until := x.typing[j]
	x.mu.RUnlock()
	if !until.IsZero() && time.Now().Before(until) {
		return "typing…", true
	}
	return "", false
}

func (x *XMPP) Contacts() []Contact {
	stored := x.store.AllContacts()
	out := make([]Contact, 0, len(stored))
	for _, c := range stored {
		name := firstNonEmpty(c.Name, c.Nick)
		if name == "" {
			name = x.DisplayName(c.JID)
		}
		out = append(out, Contact{JID: c.JID, Name: name})
	}
	return out
}

func (x *XMPP) Fingerprints(chat string) []string {
	if x.omemo == nil {
		return nil
	}
	ids := x.omemo.IdentitiesFor(chat)
	sort.Slice(ids, func(i, j int) bool { return ids[i].DeviceID < ids[j].DeviceID })
	out := make([]string, 0, len(ids))
	for _, info := range ids {
		label := fmt.Sprintf("#%d (%s)\n%s", info.DeviceID, info.Trust.String(), info.Fingerprint)
		out = append(out, label)
	}
	return out
}

// ---- Common media helpers (matching Signum/WhatsUp) ----

func safeName(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == 0 || r < 32 {
			return '_'
		}
		return r
	}, s)
}

func extFor(mt string) string {
	mt, _, _ = strings.Cut(mt, ";")
	switch strings.ToLower(mt) {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "video/mp4":
		return ".mp4"
	case "audio/ogg":
		return ".ogg"
	case "audio/mpeg":
		return ".mp3"
	case "application/pdf":
		return ".pdf"
	}
	if exts, _ := mime.ExtensionsByType(mt); len(exts) > 0 {
		return exts[0]
	}
	return ""
}

func kindLabel(kind string) string {
	switch kind {
	case "image":
		return "📷 Photo"
	case "video":
		return "🎬 Video"
	case "audio":
		return "🎵 Audio"
	case "voice":
		return "🎤 Voice message"
	case "document":
		return "📄 File"
	case "sticker":
		return "Sticker"
	}
	return ""
}

// Ensure strconv is used for future extensions or formatting.
var _ = strconv.Itoa
