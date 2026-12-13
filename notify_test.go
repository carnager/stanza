package main

import (
	"os"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// fakeDaemon is a notification server that supports inline replies.
type fakeDaemon struct {
	actions chan []string
}

func (f *fakeDaemon) GetCapabilities() ([]string, *dbus.Error) {
	return []string{"body", "actions", "inline-reply"}, nil
}

func (f *fakeDaemon) Notify(app string, replaces uint32, icon, summary, body string, actions []string,
	hints map[string]dbus.Variant, timeout int32) (uint32, *dbus.Error) {
	f.actions <- actions
	return 7, nil
}

func (f *fakeDaemon) CloseNotification(id uint32) *dbus.Error { return nil }

// Runs only on a private bus, so no notification reaches the real desktop:
//
//	STANZA_DBUS_TEST=1 dbus-run-session -- go test -run TestInlineReply .
func TestInlineReply(t *testing.T) {
	if os.Getenv("STANZA_DBUS_TEST") == "" {
		t.Skip("needs a private session bus (see comment)")
	}
	srv, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	f := &fakeDaemon{actions: make(chan []string, 1)}
	srv.Export(f, notifyPath, notifyIface)
	if r, err := srv.RequestName(notifyIface, dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
		t.Fatal("could not own the notifications name", err)
	}

	n := NewNotifier()
	if !n.inlineReply {
		t.Fatal("inline-reply capability not detected")
	}
	replied := make(chan [2]string, 1)
	n.OnReply = func(chat, text string) { replied <- [2]string{chat, text} }
	n.Notify("aci:00000000-0000-0000-0000-000000000123", "Jonas", "hi", "")

	actions := <-f.actions
	want := []string{"default", "Open", "inline-reply", "Reply"}
	if len(actions) != len(want) {
		t.Fatalf("actions = %v, want %v", actions, want)
	}
	for i := range want {
		if actions[i] != want[i] {
			t.Fatalf("actions = %v, want %v", actions, want)
		}
	}
	srv.Emit(notifyPath, notifyIface+".NotificationReplied", uint32(7), "  see you then ")
	select {
	case r := <-replied:
		if r != [2]string{"aci:00000000-0000-0000-0000-000000000123", "see you then"} {
			t.Fatalf("reply = %v", r)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no reply delivered")
	}
}
