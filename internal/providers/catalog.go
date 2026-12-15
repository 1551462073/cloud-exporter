package providers

// Catalog is the product contract shipped by an adapter. Scope keys are the
// exact identifiers used by that vendor's monitoring API.
type Catalog struct {
	Name                 string
	HistoryRetentionDays int64
	Products             map[string]Product
}

type Product struct {
	Name  string
	Group string
}
