package codec

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"sync"
)

type gzipEncoder struct {
	out    bytes.Buffer
	writer *gzip.Writer
}

var encoders = sync.Pool{New: func() any {
	enc := new(gzipEncoder)
	enc.writer, _ = gzip.NewWriterLevel(&enc.out, gzip.BestSpeed)
	return enc
}}

func Pack(b []byte, min int) (string, []byte, error) {
	if len(b) < min || len(b) == 0 {
		return "plain", b, nil
	}
	return packGzip(b)
}

func packGzip(b []byte) (string, []byte, error) {
	enc := encoders.Get().(*gzipEncoder)
	enc.writer.Reset(&enc.out)
	defer func() {
		// Large, incompressible pages should not pin their scratch space.
		if enc.out.Cap() > 256<<10 {
			enc.out = bytes.Buffer{}
		} else {
			enc.out.Reset()
		}
		encoders.Put(enc)
	}()
	if _, e := enc.writer.Write(b); e != nil {
		return "", nil, e
	}
	if e := enc.writer.Close(); e != nil {
		return "", nil, e
	}
	if enc.out.Len() >= len(b) {
		return "plain", b, nil
	}
	return "gzip", bytes.Clone(enc.out.Bytes()), nil
}

func Unpack(codec string, b []byte) ([]byte, error) {
	switch codec {
	case "plain":
		return b, nil
	case "gzip":
		return unpackGzip(b)
	default:
		return nil, errors.New("unknown stored codec")
	}
}

type gzipDecoder struct {
	input  bytes.Reader
	reader gzip.Reader
}

var decoders = sync.Pool{New: func() any { return new(gzipDecoder) }}

func unpackGzip(b []byte) ([]byte, error) {
	d := decoders.Get().(*gzipDecoder)
	d.input.Reset(b)
	defer func() {
		// Keep the inflate window, release the archived page.
		d.input.Reset(nil)
		decoders.Put(d)
	}()
	if err := d.reader.Reset(&d.input); err != nil {
		return nil, err
	}
	defer d.reader.Close()
	return io.ReadAll(&d.reader)
}
