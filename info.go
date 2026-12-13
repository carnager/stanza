package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const infoPage = 30

type infoDetail struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func (a *App) mediaFile(chat, id string) (string, error) {
	if jid, ok := strings.CutPrefix(id, "avatar:"); ok {
		p, err := a.avatars.Original(jid)
		if err == nil && p == "" {
			err = fmt.Errorf("no profile photo")
		}
		return p, err
	}
	return a.xmpp.DownloadMedia(chat, id)
}

func (a *App) saveName(id, path string) string {
	jid, ok := strings.CutPrefix(id, "avatar:")
	if !ok {
		return displayName(path)
	}
	name := strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r < 32 {
			return -1
		}
		return r
	}, strings.TrimPrefix(a.xmpp.DisplayName(jid), "~"))
	return strings.TrimSpace(name) + " profile photo.jpg"
}

func (a *App) mediaTile(chat string, m Msg) string {
	if m.Kind == "video" && !strings.HasSuffix(m.Media, "_thumb.jpg") {
		mi, ok := a.xmpp.MediaInfo(chat, m.ID)
		if !ok {
			return ""
		}
		if mi.Local != "" {
			if p := a.previews.Get(mi.Local, "video", func() { a.markDirty("*info") }); p != "" {
				return "file://" + p
			}
		} else if mi.Size <= 32<<20 {
			a.xmpp.AutoDownload(chat, m.ID)
		}
		return ""
	}
	if m.Media == "" {
		a.xmpp.AutoDownload(chat, m.ID)
		return ""
	}
	return "file://" + m.Media
}

func (a *App) loadInfoMedia(chat string) {
	counts := a.store.ChatCounts(chat)

	var mk []string
	var mr [][]any
	for _, m := range a.store.History(chat, a.infoLimits["media"], "image", "video") {
		mk = append(mk, m.ID)
		mr = append(mr, []any{m.ID, a.mediaTile(chat, m), m.Kind})
	}
	a.mediaModel.Update(mk, mr)

	var fk []string
	var fr [][]any
	for _, m := range a.store.History(chat, a.infoLimits["files"], "document") {
		name := strings.TrimPrefix(strings.SplitN(m.Text, "\n", 2)[0], "📄 ")
		info := ""
		if mi, ok := a.xmpp.MediaInfo(chat, m.ID); ok {
			info = fileLabel(mi)
			if mi.Name != "" {
				name = mi.Name
			}
		}
		fk = append(fk, m.ID)
		fr = append(fr, []any{m.ID, name, info, shortTime(m.TS)})
	}
	a.fileModel.Update(fk, fr)

	var lk []string
	var lr [][]any
	seen := map[string]bool{}
	for _, m := range a.store.LinkMessages(chat) {
		text := m.Text
		if strings.Contains(text, "```") {
			text = codeBlockRe.ReplaceAllString(text, "")
		}
		for i, u := range urlRe.FindAllString(text, -1) {
			if seen[u] {
				continue
			}
			seen[u] = true
			if len(lk) >= a.infoLimits["links"] {
				continue
			}
			var previewMeta *LinkPreviewMeta
			if i == 0 {
				previewMeta = m.Meta.Preview
			}
			lp := a.links.Get(u, previewMeta, false, nil)
			title, site, image := u, "", ""
			if pu, err := url.Parse(u); err == nil {
				site = strings.TrimPrefix(pu.Hostname(), "www.")
			}
			if lp != nil {
				if lp.Title != "" {
					title = lp.Title
				}
				if lp.Site != "" {
					site = lp.Site
				}
				if lp.Image != "" {
					image = "file://" + lp.Image
				}
			}
			lk = append(lk, u)
			lr = append(lr, []any{u, title, site, image, shortTime(m.TS)})
		}
	}
	a.linkModel.Update(lk, lr)

	a.set("infoMediaTotal", counts.Media)
	a.set("infoFilesTotal", counts.Files)
	a.set("infoLinksTotal", len(seen))
}

func (a *App) infoDetails(chat string) []infoDetail {
	var out []infoDetail
	out = append(out, infoDetail{"Jabber ID", chat})
	if ct, ok := a.store.Contact(chat); ok {
		if ct.Subscription != "" {
			out = append(out, infoDetail{"Subscription", ct.Subscription})
		}
	}
	encLabel := "OMEMO"
	if !a.store.Encrypted(chat) {
		encLabel = "Plaintext (unencrypted)"
	}
	out = append(out, infoDetail{"Encryption", encLabel})
	if a.xmpp != nil {
		if fps := a.xmpp.Fingerprints(chat); len(fps) > 0 {
			out = append(out, infoDetail{"OMEMO devices", strings.Join(fps, "\n")})
		}
	}
	if c := a.store.ChatCounts(chat); c.Messages > 0 {
		v := thousands(c.Messages) + " stored"
		if c.First > 0 {
			v += ", since " + time.Unix(c.First, 0).Format("2 January 2006")
		}
		out = append(out, infoDetail{"Messages", v})
	}
	return out
}

func (a *App) setInfoDetails(d []infoDetail) {
	b, _ := json.Marshal(d)
	a.set("infoDetails", string(b))
}
