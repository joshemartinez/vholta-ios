# Protocol of Vholta 3

Enough detail to review it or to write another program that understands it. The code wins if they differ.
[SECURITY.md](SECURITY.md) says what it is for and where it stops.

Numbers are big-endian. `‖` joins bytes. Labels start with `vh3/`; those that start with `vh2/` are kept so
that communities made with version 2 are still valid. Versions 2 and 3 **cannot** link with each other.

## 1. Identity

- A person is an Ed25519 key pair. The ID is the public key in hex. The seed is the account.
- The same key gives an X25519 key for sealed boxes (`u = (1+y)/(1−y) mod p`).
- Every signature is made under a label (`link/…`, `msg`, `event`…), so that one made for something is
  useless for anything else.
- A **device** has a random name. An address is `user` or `user/device`. All the devices of an account share the
  identity; each one has its own logs, daily keys, announcements and addresses.

## 2. Links

The same over TCP in the local network, Tor, QUIC between routers and Bluetooth.

```
A → B   X25519 public (32) ‖ ML-KEM-768 public (1184) ‖ knock (16)
B → A   X25519 public (32) ‖ ML-KEM-768 ciphertext (1088)
keys  = HKDF-SHA256(x25519 ‖ kem, salt = SHA-256("vh3/link" ‖ everything so far), "vh3/link", 64)
B → A   frame 'h': public key, signature of the transcript, device
A → B   the same, and how it reached B
```

- `knock = HMAC(SHA-256("vh3/knock|" ‖ ID of B), what goes before)`. Without the right knock B closes without
  a word: walking through addresses does not find anybody.
- B proves who it is before A does.
- Frames: length, then type and body sealed with ChaCha20-Poly1305, one key in each direction and a counter as
  nonce. Compressed when it helps. 1 MiB at most.
- Three queues: control, conversation and bulk. Bulk is always asked for, so a slow road never delays messages.
- Repeated links with the same device: the faster kind stays; with the same kind, the one started by the smaller
  address, unless the other is more than 5 seconds newer. In that case whoever called had lost the old one.

**Neighbours.** With the knock for `anyone` neither side says who it is. A neighbour link only carries sealed
packets. Both exchange 8 random bytes, to notice when two links lead to the same device or to themselves.

## 3. Announcements

Each device has a 16-byte beacon key that travels in its card. Every 10 minutes (*epoch*) it gives a new token
for each purpose. Whoever has the card computes the tokens of the epoch, the one before and the next.

| Where | Contents |
| --- | --- |
| Local network, UDP 7743, every 3 s | `0x33` ‖ flags ‖ token (8) ‖ nonce ‖ sealed address and port ‖ name for neighbours (8) and port ‖ optional open card |
| Bluetooth LE, company 0xFFFF | `0x30`+flags ‖ token (8) ‖ masked address and channel; or flags ‖ name for neighbours (8) ‖ channel |
| Bluetooth LE, from an iPhone | the first 16 bytes of the same, as a service of 128 bits, next to the service `FFF7` |
| Mesh | packet `here` with the token and the sealed route name |

Whoever is invisible sends random bytes of the same size in the local network and nothing by Bluetooth. Computers
only announce themselves to friends by Bluetooth, because that announcement carries a fixed address (masked).

Flag `8` in the local network means "I cannot hear what is said to everybody": iOS keeps that for programs with a
permission that Apple gives by hand. Whoever hears it has to call, and may answer with its own announcement to that
address alone, at most once every 5 seconds. An iPhone sends its announcement to each address of the network, one by one,
every 40 seconds.

By Bluetooth iOS can hear the bytes of a company but not send them. An iPhone hears an Android phone and calls it; the
Android phone does not hear the iPhone.

Bluetooth channels: 1–30 are RFCOMM (computers), 128 and up are L2CAP over LE (phones, Android 10 or later).

## 4. Mesh

```
packet = id (16) ‖ ttl (1) ‖ kind (1) ‖ tag (8) ‖ src (8) ‖ dst (8) ‖ sealed body
```

- `src` is a random route name that changes every 40 minutes. Devices learn "that name came through this link" and
  the answer goes back that way. An unknown `dst` goes to everyone.
- `tag` tells the reader that it is for them. Only the two people can compute it, and it changes every day.
- TTL 6, plus one at random so that the first step cannot be told apart.
- **Tree** (Plumtree). A packet is sent whole through some links and only announced (`H`) through the rest. A
  repeated one makes that link announce from then on (`P`); one that does not arrive is asked for (`W`).

## 5. What travels without a direct link

Every device makes a new key pair (X25519 + ML-KEM-768) each day and publishes it in its card, signed. The private
half is erased 16 days after the next one appears.

| Box | Use |
| --- | --- |
| 2, static | First contact, when only the friend code is known. X25519 with the identity |
| 3, mail | For every device of a person (8 at most), opened at any time in the next 14 days |
| 4 and 5, session | Between two devices that are around: a key agreed once lasts 30 minutes, only in memory |

Inside there is always a message signed by its author, with whom it was meant for.

**Mail.** What must arrive is kept by its author until it is confirmed and, meanwhile, one or more people who are
online (own nodes first, then friends) hold the sealed copy: 128 KB for each, 400 pieces and 16 MB in all.

## 6. Spaces

A community, a group and a conversation are the same: a signed genesis, a key and one log for each `author/device`.

- An event is a signed header (space, author, device, number, Lamport clock, time, type, hash of the body) and a
  body. The body can be erased without breaking the log.
- Everyone replays the events in the same order (clock, then ID) and checks every permission, so a modified program
  cannot grant itself anything.
- Syncing is telling how much of each log one has. Any member can serve the rest.
- The space of a direct conversation has a key that comes from both identities (`dm`).
- **Keys.** An event `key` hands a new key, sealed for each member. It happens when somebody is removed, when somebody
  leaves, and each week. Someone removed has a cut: what they write later does not count.
- Private channels have their own keys (`ch.key`), only for those who can see them.
- **Invites** (`vholta:j.`) carry the private half of a key made for them. The space has the public half with its expiry
  and limit, so they can be revoked. Any member who is online can let the person in.

**Since 3.1** a community has more events. Versions 3.0 keep them without understanding them and pass them on.

| Event | What it says |
| --- | --- |
| `thread` | Name of a thread, closed or open. A room is `channel` or `channel/root message`; a post of a forum is the root |
| `asset`, `asset.del` | Sticker, GIF or sound: name and the file (section 7) |
| `automod` | Words, links, repeated messages. Every member hides the same things, because every member applies the same rules |
| `plan.put`, `plan.del`, `plan.go` | An event, and who is going |
| `bot.put`, `bot.del` | Face and commands of a bot and the channels that it is allowed in. The program is not there |
| `hush` | Somebody cannot be heard in calls until it is taken back |

A preview of a link is part of the message: title, text and a small picture that its author made.

## 7. Files

- 64 KB pieces, each sealed with the key of the file, which only travels inside the message. The ID is the hash of
  the list of hashes. Pieces are checked one by one and come from several people at once. 512 MB at most.
- **For people who are away** (`bk.*`): the sender asks someone who is online to keep the sealed file, up to 100 MB each,
  1 GB in all, 14 days. When the reader appears they are told where it is.

## 8. Direct internet

Off until chosen. UPnP or a port opened by hand first. If that is not possible:

1. Each side asks a STUN server (one of its own nodes first, then Cloudflare or Google) how it is seen.
2. They exchange it over the link they already have, usually Tor, with a random token.
3. Both send STUN packets at the same time from the same socket. Their number comes from the token.
4. QUIC runs over the hole, with throwaway certificates, and the handshake of section 2 inside: that one is what
   proves who is there.

It only happens between friends who both chose it.

## 9. Calls

- Who is in a channel is a signed beat inside the space.
- WebRTC, every one with every one, with sealed signalling. With the direct connection off only addresses of the
  local network are used.
- Private calls: Opus frames of 20 ms inside the links (`a`), or through a common friend.
- **Someone in the middle** (frame `v`, since 3.1). With 5 people or more, or when somebody hides their address, one
  node or one member copies the call to the rest. Everyone sends each thing once.

```
room  = HMAC-SHA256(secret of the space, "vh3/call|" ‖ channel), 16 bytes
piece = nonce (12: key number ‖ stream ‖ counter) ‖ ChaCha20-Poly1305(14 KB at most)
        additional data: room ‖ stream ‖ flags ‖ address of the author
```

- Streams: voice, camera, screen and sound of the screen. Opus for sound; VP8 and VP9 for pictures.
- The key of each one's pieces goes sealed from device to device: a node in the middle cannot open it. Someone who
  arrives gets a key worked out from the last one, which cannot be turned back. When someone leaves there is a new one.
- Video only goes to those who are looking at it. Whoever is in the middle drops pictures, never voice, when a link
  cannot keep up, and asks for a whole one.
- Who does it: own nodes first, then members who offer, by how good their connection is. If someone cannot reach the
  one that was chosen, everybody moves to another. A node serves its people and whoever is in a call with them.

## 10. Several devices

- The one that is in shows `vholta:d.`: addresses and a secret that lasts 10 minutes and works once.
- The new one calls it. Both prove they know the secret, bound to that link, and show the same six digits. The person
  confirms, and the seed and the account travel over the link.
- What they share (friends, communities, folders, what was read) is a list of items where the last change wins.
- A removed device gets an order to erase itself from any of the others, and its card is replaced by an empty one.

## 11. Own node

`vholta-node` is the same engine without interface or keys of anybody. It shows `vholta:n.`: its ID, addresses and a
secret. The first who presents it is the owner.

- It keeps mail, files (20 GB) and *topics*: logs of the spaces that use it, sealed with a key that members derive
  from the one of the space. 256 MB each, 60 days.
- A topic has a random-looking name. The node knows who asks for it, not what it is.
- It also answers how its people are seen from outside, so that they do not have to ask third parties.

## 12. Versions

```
signed file = program ‖ sheet (JSON) ‖ signature (64) ‖ length of the sheet and signature (4) ‖ "VHSIGN1\n"
```

- Ed25519 over `vholta-release-v1\n ‖ sheet`. The sheet has version, platform, size, SHA-256 and date.
- A Windows or Linux program works with the sheet at its end. Android does not allow it: the app takes the
  sheet off before installing, and Android checks its own signature as well.
- Friends tell each other which versions they have (`up.have`) and bring the one they need, sealed like any file. It
  is checked before it is kept and again before it is installed. Older ones are refused.

## 13. Codes

`vholta:` ‖ letter ‖ `.` ‖ base64url with 4 bytes of checksum.

| Letter | What it is | Secret |
| --- | --- | --- |
| `f` | friend: ID and addresses | No, but it shows where you are |
| `j` | invite to a community | Yes, until it expires or is revoked |
| `d` | link a device | Yes, 10 minutes |
| `n` | claim a node | Yes, until used |
| `v` | check a friend | No |

## 14. On disk

- Every record is sealed with AES-256-GCM inside XChaCha20-Poly1305, with keys derived for each purpose.
- Without password the ring of keys is sealed with a random key, kept twice: by the system (DPAPI, Keystore) and
  wrapped with the recovery code (Argon2id).
- With password: Argon2id opens the private half of a pair ML-KEM-1024 + X25519, and that one the ring.
