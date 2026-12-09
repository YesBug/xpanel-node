package singbox

import (
	"testing"

	N "github.com/sagernet/sing/common/network"
)

type packetTransport struct{ N.PacketConn }

func TestPacketCopyCountsUploadAndDownloadSeparately(t *testing.T) {
	transport := &packetTransport{}
	stats := &userStats{}
	conn := &trackedPacketConn{PacketConn: transport, us: stats}

	reader, reads := N.UnwrapCountPacketReader(conn, nil)
	writer, writes := N.UnwrapCountPacketWriter(conn, nil)
	if reader != transport || writer != transport || len(reads) != 1 || len(writes) != 1 {
		t.Fatalf("packet copy lost counters: read=%d write=%d", len(reads), len(writes))
	}
	reads[0](1200)
	writes[0](64)
	if stats.upload.Load() != 1200 || stats.download.Load() != 64 {
		t.Fatalf("upload=%d download=%d", stats.upload.Load(), stats.download.Load())
	}
}
