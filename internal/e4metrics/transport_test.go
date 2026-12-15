//go:build e4measure

package e4metrics

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

type partialWriter struct{}

func (partialWriter) Write(p []byte) (int, error) { return len(p) / 2, io.ErrShortWrite }
func (partialWriter) Close() error                { return nil }

type partialReader struct{}

func (partialReader) Read(p []byte) (int, error) {
	copy(p, []byte("abc"))
	return 3, io.ErrUnexpectedEOF
}
func (partialReader) Close() error { return nil }

func TestTransportCountsOnlyActualEndpointBytes(t *testing.T) {
	mu.Lock()
	startRead, startWrite := counters["transport_read_bytes"], counters["transport_write_bytes"]
	mu.Unlock()
	var replay bytes.Buffer
	replay.Write([]byte("internal buffer replay"))
	if _, e := io.ReadAll(&replay); e != nil {
		t.Fatal(e)
	}
	mu.Lock()
	gotRead, gotWrite := counters["transport_read_bytes"], counters["transport_write_bytes"]
	mu.Unlock()
	if gotRead != startRead || gotWrite != startWrite {
		t.Fatal("internal codec replay counted")
	}
	r := TransportReader(partialReader{})
	w := TransportWriter(partialWriter{})
	if n, e := r.Read(make([]byte, 8)); n != 3 || !errors.Is(e, io.ErrUnexpectedEOF) {
		t.Fatal(n, e)
	}
	if n, e := w.Write([]byte("abcdef")); n != 3 || !errors.Is(e, io.ErrShortWrite) {
		t.Fatal(n, e)
	}
	mu.Lock()
	gotRead, gotWrite = counters["transport_read_bytes"], counters["transport_write_bytes"]
	mu.Unlock()
	if gotRead != startRead+3 || gotWrite != startWrite+3 {
		t.Fatal(gotRead, gotWrite)
	}
}
