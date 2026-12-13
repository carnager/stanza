package main

import (
	"encoding/json"
	"sort"
	"strings"
	"unicode"
)

type switchItem struct {
	JID      string `json:"jid"`
	Name     string `json:"name"`
	Sub      string `json:"sub"`
	Avatar   string `json:"avatar"`
	Initials string `json:"initials"`
	Tint     string `json:"tint"`
	Unread   int    `json:"unread"`
	Contact  bool   `json:"contact"`
	Number   bool   `json:"number"` // typed JID without an existing chat: starts one
	Archived bool   `json:"archived"`
}

const switcherMax = 30

func matchScore(name, q string) int {
	n := strings.ToLower(name)
	switch {
	case strings.HasPrefix(n, q):
		return 0
	case wordPrefix(n, q):
		return 1
	case strings.Contains(n, q):
		return 2
	case subsequence(n, q):
		return 3
	}
	return -1
}

func wordPrefix(n, q string) bool {
	prev := ' '
	for i, r := range n {
		if !unicode.IsLetter(prev) && !unicode.IsDigit(prev) && (unicode.IsLetter(r) || unicode.IsDigit(r)) &&
			strings.HasPrefix(n[i:], q) {
			return true
		}
		prev = r
	}
	return false
}

func subsequence(n, q string) bool {
	qr := []rune(q)
	i := 0
	for _, r := range n {
		if i < len(qr) && r == qr[i] {
			i++
		}
	}
	return i == len(qr)
}

func (a *App) switcherItems(query string) []switchItem {
	q := strings.ToLower(strings.TrimSpace(query))
	typedJID := ""
	if isValidJID(q) {
		typedJID = bareJID(q)
	}

	score := func(name, jid string) int {
		if s := matchScore(name, q); s >= 0 {
			return s
		}
		if s := matchScore(jid, q); s >= 0 {
			return s + 1
		}
		return -1
	}

	known := false
	chats := a.store.Chats()
	sort.SliceStable(chats, func(i, j int) bool { return chats[i].LastTS > chats[j].LastTS })

	type scored struct {
		it    switchItem
		score int
		order int
	}
	var out []scored
	have := map[string]bool{}
	for i, c := range chats {
		have[c.JID] = true
		name := c.Name
		if name == "" {
			name = a.xmpp.DisplayName(c.JID)
		}
		sc := 0
		if q != "" {
			if sc = score(name, c.JID); sc < 0 {
				continue
			}
			if typedJID != "" && c.JID == typedJID {
				known, sc = true, -1
			}
		} else if c.JID == a.current {
			sc = 1
		}
		sub := shortTime(c.LastTS)
		out = append(out, scored{switchItem{JID: c.JID, Name: name, Sub: sub, Avatar: a.avatars.Get(c.JID),
			Initials: initials(name), Tint: nameColor(c.JID), Unread: c.Unread, Archived: c.Archived}, sc, i})
	}
	if q != "" {
		for i, ct := range a.contactList() {
			if have[ct.JID] {
				continue
			}
			s := score(ct.Name, ct.JID)
			if s < 0 {
				continue
			}
			if typedJID != "" && ct.JID == typedJID {
				known, s = true, -1
			}
			out = append(out, scored{switchItem{JID: ct.JID, Name: ct.Name, Sub: ct.JID, Avatar: a.avatars.Get(ct.JID),
				Initials: initials(ct.Name), Tint: nameColor(ct.JID), Contact: true}, s, len(chats) + i})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score < out[j].score
		}
		return out[i].order < out[j].order
	})
	items := make([]switchItem, 0, switcherMax)
	if !known && typedJID != "" {
		items = append(items, switchItem{JID: typedJID, Name: "Message " + typedJID, Sub: "Start a new chat with this JID",
			Initials: "@", Tint: "#1c9d78", Number: true})
	}
	for _, s := range out {
		if len(items) == switcherMax {
			break
		}
		items = append(items, s.it)
	}
	return items
}

func (a *App) refreshSwitcher(query string) {
	b, _ := json.Marshal(a.switcherItems(query))
	a.set("switcherItems", string(b))
}
