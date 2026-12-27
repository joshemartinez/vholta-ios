package core

import (
	"regexp"
	"strings"
)

// The OS only needs a destination and a preview. Never send attachment keys or the message itself.
type Notification struct {
	Space string `json:"space"`
	Room  string `json:"room"`
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
	Text  string `json:"text,omitempty"`
	Sound bool   `json:"sound"`
}

var spoiler = regexp.MustCompile(`(?s)\|\|.*?(?:\|\||$)`)
var mention = regexp.MustCompile(`<[@#][^>]+>`)

func (n Notice) Notification(show, sound bool) Notification {
	out := Notification{Space: n.Space, Room: n.Ch, ID: n.Msg.ID, Sound: sound}
	if !show {
		return out
	}
	out.Title = clip(oneLine(n.Title), 120)
	m := n.Msg
	text := strings.TrimSpace(m.Text)
	if m.Title != "" {
		text = m.Title
	}
	if text == "" && m.Poll != nil {
		text = m.Poll.Q
	}
	if text == "" && len(m.Files) != 0 && !m.Files[0].Spoil && !m.Files[0].Voice {
		text = m.Files[0].Name
	}
	text = spoiler.ReplaceAllString(text, "•••")
	text = mention.ReplaceAllString(text, "…")
	out.Text = clip(oneLine(text), 180)
	return out
}
