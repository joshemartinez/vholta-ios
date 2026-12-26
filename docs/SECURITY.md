# Security of Vholta 3

What Vholta protects, against whom, and what it does not protect. It is written for people who decide
whether to trust it and for whoever audits it. [PROTOCOL.md](PROTOCOL.md) has the details.

**Vholta has not been audited by anyone outside the project.** The cryptography comes from the Go standard
library and `golang.org/x/crypto`; the way the pieces are put together is our own. Until somebody
independent reviews it, do not bet your life or your freedom on it.

## What we try to protect

1. What people say: messages, files, calls, names of channels, profiles.
2. Who talks with whom.
3. Where people are: their internet address.
4. What is stored on a device that is lost, stolen or copied.
5. That the program is the one its makers published.

## Against whom

| Who | What they get |
| --- | --- |
| Someone in the same network, or the internet provider | That a device uses Vholta (port, size and rhythm of the traffic). With Tor on, that it uses Tor, unless it uses bridges. Not who it is, nor who its friends are |
| Someone listening to Bluetooth | That someone nearby uses Vholta. The announcement changes every ten minutes and means nothing to strangers |
| People who carry packets for others | Size and time of sealed packets, and random route names that change every 40 minutes |
| A friend who keeps mail or files for someone away | Whom it is for, how much it takes and when. Not the content |
| Your own always-on node | Who its owner and their people are, how much there is and who comes for it. Not the content |
| Another member of a community | Everything written where they can read, and who the members are. Whoever can read can also copy |
| A stranger who has your ID or friend code | They can send you a request. Whoever also knows an address of yours can check that you are there |
| Whoever copies the data folder | Nothing, without the user session of that computer, the password or the recovery code |
| Whoever uses your computer with your session open | Everything, unless there is a password |

## What it does

**On the way**

- Every link, on any road (local network, Bluetooth, direct internet or Tor), starts with a hybrid
  exchange: X25519 and ML-KEM-768. Both would have to be broken. The keys only live in memory, so what was
  recorded today cannot be opened with an identity stolen tomorrow.
- The side that is called proves who it is first. The caller never tells its name to the wrong person.
- What travels through other people, or waits for someone who is away, is sealed with keys of each device
  that change every day. The private halves are erased 16 days after being replaced, because mail waits up
  to 14 days.
- Communities change their key when somebody is removed, when somebody **leaves**, and every week. Private
  channels have keys of their own.
- Calls: with the direct connection off, voice goes inside the encrypted links and nobody learns the
  address of anyone. WebRTC only uses addresses of the local network.
- Big calls, and video of people who hide their address, go through a node or a member who copies sealed
  pieces. A node does not have the keys: those go sealed from device to device, and change when someone leaves.
  A member only does it while in the same call, so they hear what everybody there hears.

**Discretion**

- Announcements in the local network and by Bluetooth are tokens that change every ten minutes. Only
  those who have your card recognise them. Nothing shows your name unless you turn on "Show my name to
  whoever is nearby".
- Nothing is asked to anybody outside when the program starts. The direct connection, which needs to ask
  Cloudflare or Google how your address looks from outside, is **off** until you choose it.
- With Tor on, your address on the internet is an onion address.

- The preview of a link is made by whoever sends it, only when they accept (or always, or never: it is a setting).
  Readers never touch the site. With Tor on, the visit goes through Tor.
- The noise filter, the sounds and the stickers work without asking anybody outside.

**Bots**

- A bot runs in the computer of its owner, without files, network or access to the system. It only hears the channels
  that the community allowed, and it is always shown as a bot, with the name of its owner.

**On disk**

- Everything is encrypted with AES-256-GCM inside XChaCha20-Poly1305, with unrelated keys.
- Without a password, the key is sealed by the system: DPAPI on Windows, Keystore on Android, and on
  iOS a key that never leaves the Secure Enclave. The files
  alone, copied to another place, do not open. A recovery code (120 bits) opens them if the system is
  reinstalled.
- With a password, the key comes from Argon2id. The panic PIN erases the keys before anything else.
- What the author of a message deletes is erased from the disk of everyone who receives the order.

**Knowing who is who**

- The identity is a public key: nobody can be given another one by a server, because there is none. But a
  friend code can be swapped **on the way** (someone who controls the chat where you paste it). Two
  friends can compare 60 digits or scan a code to rule that out.

**The program**

- Every version is signed with an Ed25519 key whose public half is inside the program. Versions travel
  from friend to friend; only a signed, newer one for that kind of device is accepted.
- Settings > About tells whether the copy that runs is authentic and shows its SHA-256.

## What it does not do

Known limits, so that nobody finds them the hard way.

1. **A device you take off your account had its keys.** It erases itself the next time it meets another of
   yours, but a dishonest one could keep the identity. If it was stolen and had no password, make a new
   identity and tell your friends.
2. **First contact.** The first message to someone whose card was never seen is sealed with their
   long-term key. It has no forward secrecy; everything after it does.
3. **Your node keeps logs of direct messages if you have several devices.** They are sealed with a key that
   comes from both identities and does not change. Whoever took that node **and** one of the two
   identities could read them.
4. **New keys of a community** are handed to each member sealed to their identity. Whoever steals the
   identity of a member and has the recorded log can open the keys that were meant for that member.
5. **What a moderator deletes** from others stays on disk, hidden, for up to 24 hours, in case the
   moderator turns out to have been removed before.
6. **Nobody can force others to forget.** Someone with a modified program can keep everything they were
   able to read, including deleted and disappearing messages.
7. **With the direct connection on**, your friends, and whoever is in a call with you, see your internet
   address. That is what direct means.
8. **Whoever is in the middle of a call** knows which devices take part, when, and how much each one sends, and sees
   the address of those who connect directly to them. A node cannot hear or see it. Without anybody who can do it, video
   needs the direct connection or the same local network. Through Tor it depends on how fast Tor is that day.
9. **Two routers of the hardest kind** (symmetric NAT on both sides) cannot be joined directly. Tor is
   used instead.
10. **Traffic analysis.** Vholta does not send cover traffic. Someone who sees the connections of two
    people at once can guess from the rhythm that they talk. Tor does not prevent that either.
11. **A modified system wins.** Malware running as you reads the screen and the memory like you do.
12. **Bluetooth on Windows** only calls other computers, and phones cannot recognise a computer that is a
    stranger. A phone and a computer that are friends do find each other.
13. **Android** has no push server behind: the app stays open with a permanent notice, and some
    manufacturers close it anyway unless it is left out of the battery saving.
    **iOS** goes further: it stops the app seconds after leaving it. Messages wait until it is opened, except during
    a call. Only a server could wake it up, and there is none.
14. **On Linux** (the always-on node) there is no system keyring in use: the key is in the folder, readable
    by that user. It only opens the identity of the node, never the content it keeps.
15. **The Windows program has no Authenticode certificate**, so Windows shows a warning the first time.
    That is another signature, paid to a company; it does not replace the one described above.

16. **People in the same call trust each other.** Pieces are sealed with a key that all of them have, not signed one by
    one. Someone with a modified program who is in the call **and** in the middle could pass off sound as somebody else's.
17. **The owner of a bot can keep what the bot hears**, like any other member of those channels could.
18. **Automatic filters hide, they do not prevent.** Every member's program applies them. The message still exists and
    a modified program can show it.
19. **Asking for the preview of a link** tells that site that someone looked at it, from your address if Tor is off.
20. **On iOS, Tor and its bridges run inside the app**, because the system does not let it start other programs. A fault
    in Tor would be a fault in Vholta. The library is built by the iCepa project (Onion Browser, Orbot) and is only
    accepted with the exact SHA-256 written in `ios/build.sh`. Only the Snowflake and WebTunnel bridges are there.
21. **The iOS app is not signed by us.** Whoever installs it signs it with their own Apple account, so what tells a good
    copy from a bad one is the SHA-256 that GitHub Actions publishes next to it.
22. **Keys that work inside other programs** (push to talk) only watch the keys you chose, and only during a call.

## Keys that must not be lost

The signing key and the key of the Android package live outside of the repository. Whoever has the
first can publish versions that every copy accepts. Whoever loses it can never publish another one for the
copies that already exist. Keep it in two places, offline if possible.

## For auditors

Where to look first, by how much would be lost if it were wrong:

| What | Where |
| --- | --- |
| Handshake and frames of a link | `internal/core/link.go` |
| Sealed mail, daily keys, sessions | `internal/core/sealed.go`, `post.go` |
| Identity, conversion Ed25519 → X25519, sealed boxes | `internal/core/identity.go` |
| Signed logs, order and permissions | `internal/core/event.go`, `space.go`, `state.go` |
| Handing over keys, invites, leaving | `internal/core/actions.go` |
| Announcements | `internal/core/beacon.go`, `internal/nearby` |
| Several devices and pairing | `internal/core/account.go`, `pair.go` |
| Things kept for others, own node | `internal/core/depot.go`, `keeper.go` |
| Storage, password, system keyring | `internal/vault`, and `ios/Vholta/Guard.swift` on iOS |
| Someone in the middle of a call | `internal/core/relay.go` |
| Bots and what they can reach | `internal/bots` |
| Visiting a link to show it | `internal/preview` |
| Signed versions | `internal/release`, `versions.go`, `cmd/vholta-sign` |
| Parsers of what strangers send | `ReadLAN` and `ReadBT` in `beacon.go`, `decodePacket` in `node.go`, `internal/netx/sniff.go` |

Questions we would ask:

- Can a member without permission make others accept an event, or make two honest members end up with a
  different state?
- Can someone who carries packets tell apart two people, or follow one across a change of route name?
- Can a removed member read anything written after the change of key reaches the writer?
- Can a stranger make the program use much memory, disk or time?
- Can whoever is in the middle of a call learn a key, or make someone hear what was not said?
- Can a bot get out of its interpreter, or a link make the program visit something in the local network?
- Can a version that is not signed, or an old one, get installed?

Tests: `go test ./internal/...`. The core tests run whole networks of nodes in memory and on local ports.

## Telling us about a problem

If you find a hole, tell the author in private before publishing it, with the steps to reproduce it.
