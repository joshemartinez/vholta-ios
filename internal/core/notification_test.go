package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNotificationPreview(t *testing.T) {
	n := Notice{Space: "space", Ch: "channel/thread", Title: "Ana", Msg: &MessageView{
		Message: &Message{ID: "message", Text: "Hello ||hidden\ntext|| <@user>", Files: []File{{Name: "file", Key: "private"}}},
	}}
	hidden := n.Notification(false, false)
	if hidden.Title != "" || hidden.Text != "" || hidden.Sound || hidden.Room != n.Ch || hidden.ID != n.Msg.ID {
		t.Fatal(hidden)
	}
	shown := n.Notification(true, true)
	if shown.Title != "Ana" || shown.Text != "Hello ••• …" || !shown.Sound {
		t.Fatal(shown)
	}
	n.Msg.Text = ""
	n.Msg.Files[0].Spoil = true
	if n.Notification(true, false).Text != "" {
		t.Fatal("spoiler filename exposed")
	}
	raw, err := json.Marshal(n.Notification(true, false))
	if err != nil || strings.Contains(string(raw), "private") {
		t.Fatal("attachment data exposed", err)
	}
}

func TestReadNotice(t *testing.T) {
	ana, beto := newPeer(t, "Ana"), newPeer(t, "Beto")
	ana.befriend(beto)
	dm := ana.write(beto, "first")
	second := ana.say(dm, dmChannel, "second")
	until(t, "both notices", func() bool { return len(beto.got("notify")) == 2 })
	first := beto.got("notify")[0].(Notice)
	if first.Title != "Ana" || first.Msg.Text != "first" {
		t.Fatal(first)
	}
	if err := beto.ReadNotice(dm, "other", first.Msg.ID); err == nil {
		t.Fatal("wrong room accepted")
	}
	if err := beto.ReadNotice(dm, dmChannel, first.Msg.ID); err != nil {
		t.Fatal(err)
	}
	page, err := beto.Messages(dm, dmChannel, "", "", 50)
	if err != nil || page.ReadID != first.Msg.ID || page.ReadID == second.ID {
		t.Fatal("read marker moved too far", err)
	}
	if err := beto.SetNotify(dm, "", "none", 0); err != nil {
		t.Fatal(err)
	}
	ana.say(dm, dmChannel, "muted")
	until(t, "muted message", func() bool { return beto.has(dm, dmChannel, "muted") })
	if len(beto.got("notify")) != 2 {
		t.Fatal("muted conversation notified")
	}
}
