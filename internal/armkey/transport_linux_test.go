//go:build linux

package armkey

import (
	"crypto/sha256"
	"encoding/binary"
	"net"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func testSocketPair(t *testing.T) (*net.UnixConn, *net.UnixConn) {
	t.Helper()
	v, e := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if e != nil {
		t.Fatal(e)
	}
	conn := func(fd int) *net.UnixConn {
		f := os.NewFile(uintptr(fd), "key-test")
		defer f.Close()
		s, e := unixConn(f)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { s.Close() })
		s.SetDeadline(time.Now().Add(time.Second))
		return s
	}
	return conn(v[0]), conn(v[1])
}

func TestARMPrivateRejectsTrailingDuplicateAncillaryAndDigest(t *testing.T) {
	const raw = `{"value":"one"}`
	type object struct {
		Value string `json:"value"`
	}
	a, b := testSocketPair(t)
	if _, e := writeObject(a, object{"one"}, requestLimit); e != nil {
		t.Fatal(e)
	}
	var v object
	if _, e := readObject(b, &v, requestLimit); e != nil || v.Value != "one" {
		t.Fatal(e, v)
	}
	for _, name := range []string{"trailing", "duplicate", "ancillary", "digest", "unknown"} {
		t.Run(name, func(t *testing.T) {
			a, b := testSocketPair(t)
			data := []byte(raw)
			if name == "duplicate" {
				data = []byte(`{"value":"one","value":"one"}`)
			}
			if name == "unknown" {
				data = []byte(`{"value":"one","other":true}`)
			}
			sum := sha256.Sum256(data)
			if name == "digest" {
				sum[0] ^= 1
			}
			var header [4]byte
			binary.BigEndian.PutUint32(header[:], uint32(len(data)))
			packet := append(append(header[:], data...), sum[:]...)
			if name == "trailing" {
				packet = append(packet, 'x')
			}
			if name == "ancillary" {
				f, e := os.Open("/dev/null")
				if e != nil {
					t.Fatal(e)
				}
				defer f.Close()
				if _, _, e = a.WriteMsgUnix(packet, unix.UnixRights(int(f.Fd())), nil); e != nil {
					t.Fatal(e)
				}
			} else if _, e := a.Write(packet); e != nil {
				t.Fatal(e)
			}
			if e := a.CloseWrite(); e != nil {
				t.Fatal(e)
			}
			var v object
			if _, e := readObject(b, &v, requestLimit); e == nil {
				t.Fatal("accepted malformed IPC")
			}
		})
	}
}
