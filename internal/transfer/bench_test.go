package transfer

import (
	"bytes"
	"context"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/opalehq/fret/internal/transfer/testserver"
)

// BenchmarkDownload measures a whole download with four connections against servers that behave as
// real ones do. `make bench` runs it.
func BenchmarkDownload(b *testing.B) {
	const (
		size = 32 << 20
		mb   = 1 << 20
	)
	data := make([]byte, size)
	src := rand.NewChaCha8([32]byte{1})
	_, _ = src.Read(data)

	for _, bc := range []struct {
		name string
		cfg  testserver.Config
	}{
		{"even", testserver.Config{Rates: []int64{8 * mb}}},
		{"slow-connection", testserver.Config{Rates: []int64{1 * mb, 8 * mb, 8 * mb, 8 * mb}}},
		{"drops", testserver.Config{Rates: []int64{8 * mb}, DropEvery: 6 * mb, Seed: 1}},
		{"two-connections-max", testserver.Config{Rates: []int64{8 * mb}, MaxConns: 2, RefuseStatus: http.StatusTooManyRequests}},
	} {
		b.Run(bc.name, func(b *testing.B) {
			b.SetBytes(size)
			for b.Loop() {
				srv := testserver.New(b, data, bc.cfg)
				path := filepath.Join(b.TempDir(), "bench.fret")
				job := &Job{URL: srv.URL, Path: path, Size: size, Segments: Plan(size, true, 4, 8*mb), Connections: 4}
				if err := NewClient("").Download(context.Background(), job); err != nil {
					b.Fatal(err)
				}
				got, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(got, data) {
					b.Fatal("content differs", err)
				}
				_ = os.Remove(path)
			}
		})
	}
}
