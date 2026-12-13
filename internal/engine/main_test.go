package engine

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
)

const sample = `{"dns":{"servers":[{"type":"local","tag":"system"}]},"inbounds":[],"outbounds":[{"tag":"direct","type":"direct","domain_resolver":{"server":"system","strategy":"ipv4_only"}}],"route":{"rules":[],"final":"direct","default_domain_resolver":"system"}}`

func envelope(config string) []byte {
	var cfg object
	json.Unmarshal([]byte(config), &cfg)
	return []byte(`{"config":` + config + `,"rev":"` + digest(cfg) + `","paused":false,"generation":0}`)
}
func TestHeartbeatPolicy(t *testing.T) {
	for payload, seconds := range map[string]int64{`{"next":5}`: 5, `{"next":30}`: 30, `{"next":45}`: 45, `{"next":3600}`: 0, `{}`: 0} {
		if int64(nextHeartbeat([]byte(payload)).Seconds()) != seconds {
			t.Fatal(payload)
		}
	}
}
func TestWildcardListen(t *testing.T) {
	if !addr("::") || !addr("0.0.0.0") || addr("ff02::1") || addr("::ffff:192.0.2.1") {
		t.Fatal("listen validation")
	}
	guard := object{"inbound": []any{"v6"}, "action": "reject", "source_ip_cidr": []any{"0.0.0.0/0", "::ffff:0:0/96"}}
	if !route(guard) {
		t.Fatal("IPv4 guard rejected")
	}
	guard["source_ip_cidr"] = []any{"::/0"}
	if route(guard) {
		t.Fatal("unexpected prefix accepted")
	}
}
func TestContract(t *testing.T) {
	if _, err := validate(envelope(sample)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(sample, "direct", "unsupported", 1), strings.Replace(sample, "\"dns\"", "\"unknown\":1,\"dns\"", 1), strings.Replace(sample, "ipv4_only", "unexpected", 1)} {
		if _, err := validate(envelope(bad)); err == nil {
			t.Fatal("accepted unsupported config")
		}
	}
}
func TestRealCore(t *testing.T) {
	bin, err := exec.LookPath("sing-box")
	if err != nil {
		t.Skip("requires sing-box")
	}
	t.Chdir(t.TempDir())
	e := engine{binary: bin, gen: -1}
	defer e.stop()
	if !e.step(envelope(sample)) || e.proc == nil {
		t.Fatal("start failed")
	}
	var d desired
	json.Unmarshal(envelope(sample), &d)
	*d.Paused = true
	msg, _ := json.Marshal(d)
	if !e.step(msg) || e.proc != nil || !e.paused {
		t.Fatal("pause failed")
	}
	// Simulate a fresh Agent process without a working control connection.
	e = engine{binary: bin, gen: -1}
	e.restore()
	if !e.paused || e.proc != nil {
		t.Fatal("manual pause must survive reboot")
	}
	if !e.step(envelope(sample)) || e.proc == nil {
		t.Fatal("resume failed")
	}
	e.stop()
	e = engine{binary: bin, gen: -1}
	e.restore()
	if e.proc == nil || e.rev == "" {
		t.Fatal("restore failed")
	}
	if _, err := os.Stat(live); err != nil {
		t.Fatal(err)
	}
}
