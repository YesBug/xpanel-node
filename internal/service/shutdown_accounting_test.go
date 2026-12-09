package service

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/cedar2025/xboard-node/internal/config"
	"github.com/cedar2025/xboard-node/internal/controlplane"
	"github.com/cedar2025/xboard-node/internal/tracker"
)

type drainingKernel struct{ *fakeKernel }

func (k drainingKernel) Stop() {
	k.fakeKernel.Stop()
	k.traffic[1] = [2]int64{30, 50}
}

type shutdownSink struct{ *lostAckSink }

func (s shutdownSink) SupportsReporting() bool { return true }

func TestShutdownPersistsBothSidesOfDrainBeforeDelivery(t *testing.T) {
	k := &fakeKernel{running: true, traffic: map[int][2]int64{1: {11, 17}}}
	s := newTestService(k)
	s.kernel = drainingKernel{k}
	cp := controlplane.NewLocalControlPlane(&config.Config{})
	sink := shutdownSink{&lostAckSink{LocalControlPlane: cp}}
	s.source, s.sink, s.tracker = cp, sink, tracker.New()
	path := filepath.Join(t.TempDir(), "traffic.db")
	var err error
	s.journal, err = openTrafficJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	s.shutdown(context.Background())
	if err := s.journal.db.Close(); err != nil {
		t.Fatal(err)
	}
	if len(sink.reports) != 1 || sink.reports[0].Traffic[1] != [2]int64{11, 17} || k.running {
		t.Fatalf("reports=%v running=%v", sink.reports, k.running)
	}
	s.journal, err = openTrafficJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.journal.db.Close()
	if err := s.sendReport(); err != nil {
		t.Fatal(err)
	}
	if len(sink.reports) != 3 {
		t.Fatalf("got %d report attempts", len(sink.reports))
	}
	if sink.reports[1].BatchID != sink.reports[0].BatchID || sink.reports[1].Traffic[1] != [2]int64{11, 17} ||
		sink.reports[2].Traffic[1] != [2]int64{19, 33} || sink.reports[2].BatchID == sink.reports[1].BatchID {
		t.Fatalf("unexpected replay or drain delta: %v", sink.reports)
	}
}
