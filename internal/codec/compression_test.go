package codec

import (
	"bytes"
	"math/rand/v2"
	"sync"
	"testing"
)

func TestPackOwnsGzipResult(t *testing.T) {
	raw := bytes.Repeat([]byte("stable-payload"), 400)
	format, archived, err := Pack(raw, 0)
	if err != nil || format != "gzip" {
		t.Fatal(format, err)
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			other := bytes.Repeat([]byte{byte(i)}, 8192+i)
			for range 12 {
				f, p, err := Pack(other, 0)
				if err != nil {
					t.Error(err)
					return
				}
				got, err := Unpack(f, p)
				if err != nil || !bytes.Equal(got, other) {
					t.Error("concurrent round-trip failed")
					return
				}
			}
		})
	}
	wg.Wait()
	got, err := Unpack(format, archived)
	if err != nil || !bytes.Equal(got, raw) {
		t.Fatal("previous result changed after encoder reuse")
	}
	random := make([]byte, 384<<10)
	rng := rand.New(rand.NewPCG(42, 17))
	for i := range random {
		random[i] = byte(rng.Uint32())
	}
	for _, b := range [][]byte{nil, random} {
		format, got, err = Pack(b, 0)
		if err != nil || format != "plain" || !bytes.Equal(b, got) {
			t.Fatal("ineffective compression must preserve original")
		}
	}
}

func TestUnpackAfterCorruptGzip(t *testing.T) {
	raw := bytes.Repeat([]byte("archive"), 300)
	format, packed, err := Pack(raw, 0)
	if err != nil || format != "gzip" {
		t.Fatal(format, err)
	}
	badCRC := bytes.Clone(packed)
	badCRC[len(badCRC)-8] ^= 1
	for _, broken := range [][]byte{[]byte("bad header"), packed[:len(packed)-3], badCRC} {
		if _, err := Unpack("gzip", broken); err == nil {
			t.Fatal("invalid gzip accepted")
		}
		got, err := Unpack("gzip", packed)
		if err != nil || !bytes.Equal(got, raw) {
			t.Fatal("valid archive failed after corrupt input", err)
		}
	}
}
