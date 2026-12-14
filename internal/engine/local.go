package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Revision uses the exact v1 wire canonicalization. Re-encode to normalize Go
// numeric and slice types before applying the shared Agent allowlist.
func Revision(config any) (string, error) {
	raw, err := json.Marshal(config)
	if err != nil {
		return "", err
	}
	var cfg object
	if json.Unmarshal(raw, &cfg) != nil || !allowed(cfg, configShape) {
		return "", errors.New("配置不符合 Agent 协议")
	}
	return digest(cfg), nil
}
func RunLocal(ctx context.Context, dir, binary string, wake <-chan struct{}, sync func(url.Values) []byte) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	v, err := exec.Command(binary, "version").Output()
	if err != nil || len(strings.Fields(string(v))) < 3 {
		return errors.New("sing-box 不可用")
	}
	e := engine{dir: dir, binary: binary, version: strings.Fields(string(v))[2], gen: -1}
	defer e.stop()
	enabled := false
	for ctx.Err() == nil {
		data := sync(e.report())
		if data == nil {
			if enabled {
				e.stop()
				for _, file := range []string{live, candidate, "paused", "state.json"} {
					os.Remove(e.path(file))
				}
				enabled = false
				e.rev = ""
				e.paused = false
				e.gen = -1
				e.failure = ""
				e.failedRev = ""
			}
		} else if !enabled {
			enabled = true
			e.restore()
			continue
		} else if e.step(data) {
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-wake:
		case <-time.After(5 * time.Second):
		case <-e.done:
			e.done = nil
			e.proc = nil
			e.failure = "crash"
			e.rev = ""
			e.failedRev = ""
		}
	}
	return nil
}

// VerifyLocal checks the fallback before an in-place upgrade, without starting it.
func VerifyLocal(dir, binary string) error {
	path := filepath.Join(dir, live)
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var cfg object
	if json.Unmarshal(data, &cfg) != nil || !allowed(cfg, configShape) {
		return errors.New("本机回退配置格式无效")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, binary, "check", "-c", path).Run()
}
