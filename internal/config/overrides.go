package config

import "slices"

// A nil section inherits its TOML values or the built-in defaults.
// An explicitly empty list disables the corresponding sources or destinations.
type Overrides struct {
	Managed    []string          `json:",omitempty"` // Only files the console created may be retired.
	Accounts   *[]Account        `json:",omitempty"`
	Outputs    *[]Destination    `json:",omitempty"`
	Collection *CollectionConfig `json:",omitempty"`
	Storage    *StorageConfig    `json:",omitempty"`
}

func (o Overrides) apply(c *Config) {
	if o.Accounts != nil {
		c.Accounts = slices.Clone(*o.Accounts)
		for i := range c.Accounts {
			c.Accounts[i].Statistics = slices.Clone(c.Accounts[i].Statistics)
		}
	}
	if o.Outputs != nil {
		c.Outputs = slices.Clone(*o.Outputs)
	}
	if o.Collection != nil {
		c.Collection = *o.Collection
	}
	if o.Storage != nil {
		path := c.Storage.Path
		c.Storage = *o.Storage
		c.Storage.Path = path
	}
}
