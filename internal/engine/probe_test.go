package engine

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"testing"
	"time"
)

func TestSampler(t *testing.T) {
	t.Chdir(t.TempDir())
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	data := fmt.Sprintf(`{"outbounds":[{"tag":"direct"},{"tag":"exit-abc","server":"127.0.0.1","server_port":%d}]}`, l.Addr().(*net.TCPAddr).Port)
	if err = os.WriteFile(live, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	s := sampler{}
	f := url.Values{}
	s.report(f, "v1")
	for i := 0; i < 100 && s.pending != nil; i++ {
		time.Sleep(10 * time.Millisecond)
		s.report(f, "v1")
	}
	if f.Get("probe_target") != "abc" || f.Get("probe_ms") == "-1" || s.pending != nil {
		t.Fatal(f)
	}
	s.report(f, "v1")
	if s.pending != nil {
		t.Fatal("duplicate probe")
	}
}
