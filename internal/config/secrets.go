package config

import (
	"errors"
	"os"
	"strings"

	"github.com/1551462073/cloud-exporter/internal/transport"
)

func ReadSecretFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot open credential file")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 65536 {
		return nil, errors.New("credential file must be private, regular and at most 64 KiB")
	}
	return transport.ReadBounded(f, 65536)
}

func (d Destination) Token() (string, error) {
	if d.TokenFile != "" {
		b, e := ReadSecretFile(d.TokenFile)
		if e != nil {
			return "", e
		}
		v := strings.TrimSpace(string(b))
		if v == "" {
			return "", errors.New("empty destination credential")
		}
		return v, nil
	}
	if d.TokenEnv != "" {
		v := os.Getenv(d.TokenEnv)
		if v == "" {
			return "", errors.New("destination credential unavailable")
		}
		return v, nil
	}
	return "", nil
}
