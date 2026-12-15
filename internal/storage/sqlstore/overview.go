package sqlstore

import (
	"context"

	"github.com/1551462073/cloud-exporter/internal/metric"
)

func (s *Store) LastPage() *metric.PageTiming { return s.lastPage.Load() }

func (s *Store) RecentDeliveries(ctx context.Context) ([]metric.DeliveryAttempt, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT kind,peer,coalesce(reason,''),started,status,count
 FROM deliveries ORDER BY id DESC LIMIT 12`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []metric.DeliveryAttempt{}
	for rows.Next() {
		var item metric.DeliveryAttempt
		if err := rows.Scan(&item.Kind, &item.Peer, &item.Reason, &item.Started, &item.HTTP, &item.Samples); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *Store) RecentArchive(ctx context.Context) (metric.ArchiveWindow, error) {
	recent := metric.ArchiveWindow{Limit: 100}
	err := s.DB.QueryRowContext(ctx, `SELECT count(stored_bytes),coalesce(sum(raw),0),coalesce(sum(stored_bytes),0) FROM (
 SELECT CASE WHEN response IS NOT NULL THEN raw_bytes END AS raw, length(response) AS stored_bytes
 FROM requests ORDER BY id DESC LIMIT ?) AS recent`, recent.Limit).Scan(&recent.Bodies, &recent.RawBytes, &recent.StoredBytes)
	return recent, err
}
