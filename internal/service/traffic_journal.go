package service

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	bolt "github.com/sagernet/bbolt"
)

// Only byte counters and batch IDs are persisted. Live IPs, credentials and
// machine telemetry are never part of the journal.
type trafficJournal struct{ db *bolt.DB }

var (
	pendingBytes = []byte("pending") // Untimestamped counters from the previous format.
	samples      = []byte("samples_v2")
	delivery     = []byte("delivery")
	inFlight     = []byte("batch")
	journalID    = []byte("journal_id")
)

type trafficBatch struct {
	ID    string
	Usage map[int][2]int64
}

func openTrafficJournal(path string) (*trafficJournal, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := bolt.Open(path, 0600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		return nil, err
	}
	err = db.Update(func(tx *bolt.Tx) error {
		if _, err := tx.CreateBucketIfNotExists(pendingBytes); err != nil {
			return err
		}
		if _, err := tx.CreateBucketIfNotExists(samples); err != nil {
			return err
		}
		_, err := tx.CreateBucketIfNotExists(delivery)
		return err
	})
	if err != nil {
		db.Close()
		return nil, err
	}
	return &trafficJournal{db: db}, nil
}

func (j *trafficJournal) add(usage map[int][2]int64, at time.Time) error {
	if len(usage) == 0 {
		return nil
	}
	payload, err := json.Marshal(usage)
	if err != nil {
		return err
	}
	return j.db.Update(func(tx *bolt.Tx) error {
		queue := tx.Bucket(samples)
		seq, err := queue.NextSequence()
		if err != nil {
			return err
		}
		// FIFO order does not depend on wall-clock adjustments.
		var key [16]byte
		binary.BigEndian.PutUint64(key[:8], seq)
		binary.BigEndian.PutUint64(key[8:], uint64(at.UnixMicro()))
		return queue.Put(key[:], payload)
	})
}

// Never mix an unacknowledged batch with later samples. A single transaction
// assigns the ID, moves the pending bytes and publishes the immutable batch.
func (j *trafficJournal) claim() (batch trafficBatch, retry bool, err error) {
	err = j.db.Update(func(tx *bolt.Tx) error {
		out := tx.Bucket(delivery)
		if old := out.Get(inFlight); old != nil {
			retry = true
			return json.Unmarshal(old, &batch)
		}
		pending := tx.Bucket(pendingBytes)
		legacy, _ := pending.Cursor().First()
		queue := tx.Bucket(samples)
		key, payload := queue.Cursor().First()
		if legacy == nil && key == nil {
			return nil
		}
		id := out.Get(journalID)
		if id == nil {
			id = []byte(uuid.NewString())
			if err := out.Put(journalID, id); err != nil {
				return err
			}
		}
		seq, err := out.NextSequence()
		if err != nil {
			return err
		}
		batch = trafficBatch{ID: fmt.Sprintf("xp1:%s:%d", id, seq), Usage: make(map[int][2]int64)}
		if legacy == nil {
			if len(key) != 16 {
				return fmt.Errorf("invalid timestamped sample key")
			}
			at := int64(binary.BigEndian.Uint64(key[8:]))
			batch.ID = fmt.Sprintf("xp2:%s:%d:%d", id, seq, at)
			if err := json.Unmarshal(payload, &batch.Usage); err != nil {
				return err
			}
			if err := queue.Delete(key); err != nil {
				return err
			}
		} else {
			if err := pending.ForEach(func(k, v []byte) error {
				if len(k) != 8 || len(v) != 16 {
					return fmt.Errorf("invalid pending traffic entry")
				}
				batch.Usage[int(binary.BigEndian.Uint64(k))] = [2]int64{
					int64(binary.BigEndian.Uint64(v[:8])), int64(binary.BigEndian.Uint64(v[8:])),
				}
				return nil
			}); err != nil {
				return err
			}
			if err = tx.DeleteBucket(pendingBytes); err != nil {
				return err
			}
			if _, err = tx.CreateBucket(pendingBytes); err != nil {
				return err
			}
		}
		data, err := json.Marshal(batch)
		if err != nil {
			return err
		}
		return out.Put(inFlight, data)
	})
	return
}

// The service permits only one sender. Collection writes only to pendingBytes.
func (j *trafficJournal) acknowledge() error {
	return j.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(delivery).Delete(inFlight) })
}
