package sqlstore

import (
	"context"
	"strings"

	"sort"
	"time"

	"github.com/1551462073/cloud-exporter/internal/codec"
	"github.com/1551462073/cloud-exporter/internal/config"
)

func manifest(tx *transaction, ids []int64, c config.StorageConfig) (string, error) {
	// Store an unchanged snapshot once, including its retention pins. Audit rows refer to its digest.
	if ids == nil {
		ids = []int64{}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	raw := codec.JSON(ids)
	key := codec.Digest(raw)
	var exists bool
	if e := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM manifests WHERE id=?)", key).Scan(&exists); e != nil {
		return "", e
	}
	if !exists {
		encoding, body, e := codec.Pack(raw, c.CompressBytes)
		if e != nil {
			return "", e
		}
		if _, e = tx.Exec("INSERT INTO manifests VALUES(?,?,?)", key, encoding, body); e != nil {
			return "", e
		}
		if tx.driver == "sqlite" {
			_, e = tx.Exec("INSERT INTO manifest_samples(manifest,sample) SELECT ?,value FROM json_each(?)", key, string(raw))
		} else {
			for start := 0; start < len(ids); start += 256 {
				chunk := ids[start:min(start+256, len(ids))]
				args := make([]any, 0, len(chunk)*2)
				for _, id := range chunk {
					args = append(args, key, id)
				}
				_, e = tx.Exec("INSERT INTO manifest_samples(manifest,sample) VALUES "+strings.TrimSuffix(strings.Repeat("(?,?),", len(chunk)), ","), args...)
				if e != nil {
					break
				}
			}
		}
		if e != nil {
			return "", e
		}
	}
	return key, nil
}

func audit(tx *transaction, kind, peer string, batch any, ids []int64, c config.StorageConfig) (int64, error) {
	key, e := manifest(tx, ids, c)
	if e != nil {
		return 0, e
	}
	now := time.Now().Unix()
	return tx.insertID(context.Background(), "INSERT INTO deliveries(kind,peer,batch,started,count,manifest) VALUES(?,?,?,?,?,?)", kind, peer, batch, now, len(ids), key)
}
