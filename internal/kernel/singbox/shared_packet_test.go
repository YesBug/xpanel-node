package singbox

import (
	N "github.com/sagernet/sing/common/network"
	"testing"
)

type framedPacket struct{ N.PacketConn }

func (framedPacket) FrontHeadroom() int { return 16 }
func (framedPacket) RearHeadroom() int  { return 8 }

func TestSharedPacketRetainsProtocolHeadroomWithoutUnwrappingIO(t *testing.T) {
	conn := limitedPacketConn{transport: framedPacket{}}
	opts := N.NewReadWaitOptions(nil, conn)
	if opts.FrontHeadroom != 16 || opts.RearHeadroom != 8 {
		t.Fatal("protocol framing lost", opts)
	}
	w, _ := N.UnwrapCountPacketWriter(conn, nil)
	r, _ := N.UnwrapCountPacketReader(conn, nil)
	if w != conn || r != conn {
		t.Fatal("copy bypasses shared bandwidth")
	}
}
