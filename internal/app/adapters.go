package app

import (
	"errors"
	"sync/atomic"

	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/metric"
	"github.com/1551462073/cloud-exporter/internal/outputs"
	"github.com/1551462073/cloud-exporter/internal/outputs/prometheus"
	"github.com/1551462073/cloud-exporter/internal/providers"
	"github.com/1551462073/cloud-exporter/internal/providers/baidu"
	"github.com/1551462073/cloud-exporter/internal/transport"
	"github.com/1551462073/cloud-exporter/internal/webui"
)

type sourceFactory struct {
	catalog          providers.Catalog
	new              func(*config.Config, providers.Archive) providers.Source
	validate         func(*config.Account) error
	checkCredentials func(config.Account, config.Account) error
}

var sourceFactories = map[string]sourceFactory{
	"baidu_bcm": {
		catalog: baidu.Catalog,
		new: func(c *config.Config, s providers.Archive) providers.Source {
			return baidu.New(c, s, transport.Client())
		},
		validate:         baidu.ValidateAccount,
		checkCredentials: baidu.CheckCredentials,
	},
}

var outputFactories = map[string]func() outputs.Sender{"prometheus_remote_write": func() outputs.Sender { return prometheus.RemoteWrite{Client: transport.Client()} }}

type generation struct {
	cfg        *config.Config
	sources    map[string]providers.Source
	sinks      map[string]outputs.Sender
	hash       string
	lastCycle  atomic.Pointer[webui.RunResult]
	collecting atomic.Bool
}

func makeGeneration(c *config.Config, s providers.Archive, hash string) *generation {
	g := &generation{cfg: c, sources: map[string]providers.Source{}, sinks: map[string]outputs.Sender{}, hash: hash}
	for key, f := range sourceFactories {
		g.sources[key] = f.new(c, s)
	}
	for key, f := range outputFactories {
		g.sinks[key] = f()
	}
	return g
}

func (g *generation) decode(meta metric.DecodeMeta, body []byte) ([]metric.Sample, error) {
	src := g.sources[meta.Target.Provider]
	if src == nil {
		return nil, errors.New("unknown recorded provider")
	}
	return src.Decode(meta, body)
}

func validateSource(a *config.Account) error {
	f, ok := sourceFactories[a.Provider]
	if !ok {
		return errors.New("unsupported account provider")
	}
	return f.validate(a)
}

var validators = config.Validators{
	Account: func(a *config.Account) error {
		if err := validateCatalogSelection(a); err != nil {
			return err
		}
		return validateSource(a)
	},
	Output: func(kind string) bool { return outputFactories[kind] != nil },
}
