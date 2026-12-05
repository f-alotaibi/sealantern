---
name: add-packet
description: Add or change a Minecraft 1.8 (protocol 47) packet in SeaLantern — serverbound (client→server, needs Read and usually a handler) or clientbound (server→client, needs Write). Use whenever a task needs a packet the server doesn't support yet, fixes a packet's fields, or wires up handling for an incoming packet.
---

# Adding a packet

Protocol 47 only. The source of truth is the 1.8.9 packet page:
https://minecraft.wiki/w/Protocol?oldid=2772100. Modern minecraft.wiki pages
have different IDs and fields, so don't use them for this.

## 1. Look it up

On the spec page, find the packet's **state** (Handshaking, Status, Login
or Play), **direction** (bound to server or bound to client), **packet ID**,
and the fields in wire order with their types. Check that the packet isn't
already defined:

```sh
grep -n "0x2A" minecraft/protocol/packet/packet_registry.go
grep -n "type PacketPlay" minecraft/protocol/packet/*.go
```

## 2. Define the struct

- Serverbound goes in `minecraft/protocol/packet/s_packets.go`, clientbound
  in `c_packets.go`.
- Name it `Packet<State><Name>`, e.g. `PacketPlayEntityEffect`. If the same
  name exists in the other direction, suffix the clientbound one with
  `Client`.
- Use exported fields in wire order with Go types that match the spec: VarInt
  becomes `int`, Byte `int8`, Unsigned Byte `uint8`, Short `int16`, Int
  `int32`, Long `int64`, Position `world.BlockPosition`, UUID `uuid.UUID`
  (stdlib `import "uuid"`), Chat `component.IChatComponent`, Slot
  `slot.SlotItem`, NBT `nbt.Compound`, entity metadata
  `metadata.MetadataMap`. Reuse enums in `minecraft/types` and add new ones
  there.

Templates already in the code: `PacketPlayEntityEffect` in `c_packets.go`
(clientbound, `Write`) and `PacketPlaySpectate` in `s_packets.go`
(serverbound, `Read`). The shape is:

```go
type PacketPlayEntityEffect struct {
	EntityID      int
	EffectID      uint8
	Amplifier     uint8 // client shows level Amplifier + 1
	Duration      int   // seconds
	HideParticles bool
}

func (packet *PacketPlayEntityEffect) Write(w *stream.ProtocolWriter) (err error) {
	if err = w.WriteVarInt(packet.EntityID); err != nil {
		return
	}
	if err = w.WriteUInt8(packet.EffectID); err != nil {
		return
	}
	if err = w.WriteUInt8(packet.Amplifier); err != nil {
		return
	}
	if err = w.WriteVarInt(packet.Duration); err != nil {
		return
	}
	return w.WriteBool(packet.HideParticles)
}
```

The signature for serverbound is `Read(r *stream.ProtocolReader, length int) error`.
`length` is the number of packet data bytes (excluding the packet ID), and
the reader is bounded to the frame. Use it only for "rest of packet" fields
such as plugin message data: subtract earlier fields with
`stream.VarIntSize` and reject negative results.

**Untrusted input.** In `Read`, never allocate or loop on a client-supplied
count without a sane upper bound, and never index with client-supplied
values without range checks. Return an error instead of panicking. Optional
fields ("only if X") must follow the spec's condition exactly.

If the packet needs a wire type that `stream` lacks, add
`Read<Type>`/`Write<Type>` to `minecraft/protocol/stream`, with a round-trip
test in `stream_test.go` (and spec vectors if the spec gives any).

## 3. Register the ID

In `minecraft/protocol/packet/packet_registry.go`, `InitRegistry()`:

```go
// serverbound: keyed by (state, id)
serverBoundPackets[packetTypeHash(types.PLAY, 0x18)] = reflect.TypeFor[PacketPlaySpectate]()
// clientbound: keyed by type
clientBoundPackets[reflect.TypeFor[PacketPlayEntityEffect]()] = 0x1D
```

A clientbound packet that isn't registered is **silently dropped** by
`WritePacket`, so check this step.

## 4. Serverbound: handle it

Add a handler in `minecraft/protocol/packet/handlers/handlers.go`.
(`PacketPlaySpectate` is decoded but has no handler yet, so it's a
real example of this step):

```go
type PlaySpectateHandler struct {
	Server server.Server
}

func (h *PlaySpectateHandler) Handle(p *connplayer.ConnectedPlayer, protoPacket protocol.Packet) {
	pk, ok := protoPacket.(*packet.PacketPlaySpectate)
	if !ok {
		return
	}
	// Fire an event (pkg/events) and let library users decide; avoid hardcoding vanilla behaviour.
}
```

Register it in `minecraft/protocol/packethandler/packet_handle.go`
`InitRegistry`. Play packets go in `playPackets[id]`; other states go in
`packets[packetTypeHash(state, id)]`. A registered serverbound type in a
non-Play state **must** have a handler, or dispatch hits a nil map entry.

If users should be able to react, add an event struct to
`pkg/events/event.go` (pointer struct, with `SetAllowed` for cancellable
ones), fire it with `h.Server.Event().Fire(e)`, and respect the result.

## 5. Clientbound: expose it

Send with `player.WritePacket(&packet.PacketPlayX{...})`. If it's something
library users will want, add a method on `ConnectedPlayer` (and `IPlayer` if
it belongs on the interface) instead of making users build packets by hand.

## 6. Verify

- Add a round-trip test for the new `Read`/`Write` pair. For clientbound
  only, assert the encoded bytes against a hand-built expected slice taken
  from the spec layout.
- `make check`.
- `make smoke` if the packet is part of login, join, chunks or movement.
  Extend `tools/probe` if the new packet is part of a flow it should check.
- Say plainly what was *not* verified, e.g. "not tested with a real 1.8
  client".
