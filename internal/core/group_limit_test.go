package core

import (
	"bytes"
	"testing"
)

func TestGroupLimit(t *testing.T) {
	owner, helper := newPeer(t, "Owner"), newPeer(t, "Helper")
	owner.befriend(helper)
	users := []string{helper.me}
	for len(users) < 100 {
		users = append(users, mustID(t).ID)
	}
	owner.under(func() {
		for _, user := range users[1:] {
			owner.people.friends[user] = &Friend{State: "friend"}
		}
	})

	if _, err := owner.CreateGroup("Too many", users); err != errGroupFull {
		t.Fatalf("100 guests: %v", err)
	}
	full, err := owner.CreateGroup("Full", users[:99])
	if err != nil {
		t.Fatal(err)
	}
	until(t, "all 100 members", func() bool { return helper.members(full) == 100 })
	if err := owner.AddToGroup(full, users[99:]); err != errGroupFull {
		t.Fatalf("101st member: %v", err)
	}

	group, err := owner.CreateGroup("One place left", users[:98])
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.AddToGroup(group, users[98:]); err != errGroupFull || owner.members(group) != 99 {
		t.Fatalf("overfull batch: %v, members: %d", err, owner.members(group))
	}
	if err := owner.AddToGroup(group, []string{helper.me, users[98], users[98]}); err != nil {
		t.Fatal(err)
	}
	until(t, "last member", func() bool { return helper.members(group) == 100 })

	file, err := owner.AddFile(bytes.NewReader([]byte("group file")), "file.dat", "application/octet-stream")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Send(full, dmChannel, Draft{Files: []File{*file}}); err != nil {
		t.Fatal(err)
	}
	until(t, "file kept for all 98 offline members", func() bool {
		helper.Engine.mu.Lock()
		defer helper.Engine.mu.Unlock()
		kept := helper.depot[file.ID]
		if kept == nil || !kept.Done || len(kept.To) != 98 {
			return false
		}
		for _, user := range users[1:99] {
			if indexOf(kept.To, user) < 0 {
				return false
			}
		}
		return true
	})
	restored := owner.restart()
	if restored.members(full) != 100 || restored.members(group) != 100 {
		t.Fatal("membership changed after restart")
	}
}
