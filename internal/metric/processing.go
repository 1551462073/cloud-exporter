package metric

// PageTiming describes one successfully replayed archive page, including queue writes.
type PageTiming struct {
	RequestID                           int64
	Samples                             int
	ReadNS, UnpackNS, DecodeNS, WriteNS int64
}

// ArchiveWindow covers bodies still retained among the latest Limit API requests.
type ArchiveWindow struct {
	Limit, Bodies         int
	RawBytes, StoredBytes int64
}

// DeliveryAttempt contains the audit metadata shown in the local console.
type DeliveryAttempt struct {
	Kind, Peer, Reason string
	Started            int64
	HTTP, Samples      *int
}
