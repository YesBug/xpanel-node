package service

import (
	"encoding/binary"
	"errors"
	bolt "github.com/sagernet/bbolt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cedar2025/xboard-node/internal/config"
	"github.com/cedar2025/xboard-node/internal/controlplane"
	"github.com/cedar2025/xboard-node/internal/tracker"
)

type lostAckSink struct {
	*controlplane.LocalControlPlane
	reports []controlplane.ReportPayload
}

func (s *lostAckSink) Report(p controlplane.ReportPayload) error {
	s.reports = append(s.reports, p)
	if len(s.reports) == 1 {
		return errors.New("response lost after commit")
	}
	return nil
}

func TestReportRetryKeepsBatchSeparateFromNewTraffic(t *testing.T) {
	s := newTestService(&fakeKernel{running: true})
	cp := controlplane.NewLocalControlPlane(&config.Config{})
	sink := &lostAckSink{LocalControlPlane: cp}
	s.source, s.sink, s.tracker = cp, sink, tracker.New()
	path := filepath.Join(t.TempDir(), "traffic.db")
	open := func() *trafficJournal {
		j, err := openTrafficJournal(path)
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	s.journal = open()
	s.tracker.Process(map[int][2]int64{1: {10, 20}}, nil, 0)
	if err := s.checkpointTraffic(time.UnixMicro(111)); err != nil {
		t.Fatal(err)
	}
	if err := s.sendReport(); err == nil {
		t.Fatal("expected lost acknowledgement")
	}
	s.tracker.Process(map[int][2]int64{1: {17, 31}}, nil, 0)
	if err := s.checkpointTraffic(time.UnixMicro(222)); err != nil {
		t.Fatal(err)
	}
	if err := s.journal.db.Close(); err != nil {
		t.Fatal(err)
	}
	// Recreate the tracker too: neither the pending nor the in-flight bytes
	// may depend on memory surviving a process restart.
	s.tracker = tracker.New()
	s.journal = open()
	defer s.journal.db.Close()
	if err := s.sendReport(); err != nil {
		t.Fatal(err)
	}
	if len(sink.reports) != 3 {
		t.Fatalf("got %d reports, want original, retry and new batch", len(sink.reports))
	}
	first, retry, next := sink.reports[0], sink.reports[1], sink.reports[2]
	if !strings.HasSuffix(first.BatchID, ":111") || !strings.HasSuffix(next.BatchID, ":222") || retry.BatchID != first.BatchID || next.BatchID == "" || next.BatchID == first.BatchID {
		t.Fatal("incorrect batch IDs")
	}
	if first.Traffic[1] != [2]int64{10, 20} || retry.Traffic[1] != first.Traffic[1] || next.Traffic[1] != [2]int64{7, 11} {
		t.Fatal("unexpected traffic on retry or next batch")
	}
}

func TestJournalKeepsSeparateSamplesAndUpgradesLegacyCounters(t *testing.T) {
	j, err := openTrafficJournal(filepath.Join(t.TempDir(), "traffic.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer j.db.Close()
	if err = j.db.Update(func(tx *bolt.Tx) error {
		var k [8]byte
		var v [16]byte
		binary.BigEndian.PutUint64(k[:], 7)
		binary.BigEndian.PutUint64(v[:8], 1)
		return tx.Bucket(pendingBytes).Put(k[:], v[:])
	}); err != nil {
		t.Fatal(err)
	}
	for i := int64(2); i <= 4; i++ {
		if err = j.add(map[int][2]int64{7: {i, i}}, time.UnixMicro(i)); err != nil {
			t.Fatal(err)
		}
	}
	for i := int64(1); i <= 4; i++ {
		b, _, err := j.claim()
		if err != nil || b.Usage[7][0] != i {
			t.Fatalf("sample %d: %v %v", i, b, err)
		}
		if i == 1 && !strings.HasPrefix(b.ID, "xp1:") {
			t.Fatal("legacy counters acquired a fabricated timestamp")
		}
		if i > 1 && !strings.HasPrefix(b.ID, "xp2:") {
			t.Fatal("timestamped sample lost capture metadata")
		}
		if err = j.acknowledge(); err != nil {
			t.Fatal(err)
		}
	}
}
