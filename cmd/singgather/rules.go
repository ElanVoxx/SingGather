package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"golang.org/x/net/idna"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
)

var slug = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
var numeric = regexp.MustCompile(`^[0-9.]+$`)

func parseRules(input string) ([]string, []M, error) {
	var items, hosts, ips []string
	seen := map[string]bool{}
	bad := errors.New("请输入域名、单个 IP 或规范 CIDR，每组最多 500 条")
	for _, v := range strings.FieldsFunc(input, func(c rune) bool { return unicode.IsSpace(c) || c == ',' || c == '，' }) {
		cidr := ""
		if ip, e := netip.ParseAddr(v); e == nil && ip.Zone() == "" {
			v = ip.String()
			cidr = netip.PrefixFrom(ip, ip.BitLen()).String()
		} else if p, e := netip.ParsePrefix(v); e == nil && p.Masked() == p {
			cidr = p.String()
			v = cidr
			if p.IsSingleIP() {
				v = p.Addr().String()
			}
		} else {
			host, e := idna.Lookup.ToASCII(strings.TrimSuffix(v, "."))
			if e != nil || len(host) > 253 || !strings.Contains(host, ".") || strings.Contains(host, "..") || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") || numeric.MatchString(host[strings.LastIndex(host, ".")+1:]) {
				return nil, nil, bad
			}
			v = strings.ToLower(host)
		}
		if seen[v] {
			continue
		}
		seen[v] = true
		items = append(items, v)
		if cidr == "" {
			hosts = append(hosts, v)
		} else {
			ips = append(ips, cidr)
		}
	}
	if len(items) < 1 || len(items) > 500 {
		return nil, nil, bad
	}
	var rules []M
	if len(hosts) > 0 {
		rules = append(rules, M{"domain_suffix": hosts})
	}
	if len(ips) > 0 {
		rules = append(rules, M{"ip_cidr": ips})
	}
	return items, rules, nil
}
func compile(ctx context.Context, input string) (Rule, error) {
	items, rules, e := parseRules(input)
	if e != nil {
		return Rule{}, e
	}
	dir, e := os.MkdirTemp("", "sg-rules-")
	if e != nil {
		return Rule{}, e
	}
	defer os.RemoveAll(dir)
	raw, _ := json.Marshal(M{"version": 1, "rules": rules})
	src := filepath.Join(dir, "source.json")
	out := filepath.Join(dir, "result.srs")
	if e = os.WriteFile(src, raw, 0600); e != nil {
		return Rule{}, e
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if exec.CommandContext(ctx, "sing-box", "rule-set", "compile", "--output", out, src).Run() != nil {
		return Rule{}, errors.New("编译失败，原规则未修改")
	}
	b, e := os.ReadFile(out)
	if e != nil || !bytes.HasPrefix(b, []byte("SRS")) {
		return Rule{}, errors.New("生成文件无效")
	}
	return Rule{Items: items, Binary: b, Revision: token(32)}, nil
}
func (s *server) editRule(ctx context.Context, f url.Values) error {
	key := strings.ToLower(strings.TrimSpace(f.Get("slug")))
	if !slug.MatchString(key) {
		return errors.New("无效规则集名称")
	}
	var r Rule
	var err error
	if f.Get("delete") != "1" {
		s.compiler.Lock()
		defer s.compiler.Unlock()
		r, err = compile(ctx, f.Get("domains"))
		if err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, exists := s.Rules[key]
	if current.Revision != f.Get("revision") {
		return errors.New("名称已使用或版本已改变，请刷新")
	}
	if !exists && len(s.Rules) >= 100 {
		return errors.New("最多 100 个规则集")
	}
	if f.Get("delete") == "1" {
		if !exists {
			return errors.New("规则不存在")
		}
		delete(s.Rules, key)
	} else {
		r.Name = key
		r.Public = f.Get("public") == "on"
		s.Rules[key] = r
	}
	if err = writeRule(s.db, key, r, f.Get("delete") == "1"); err != nil {
		if exists {
			s.Rules[key] = current
		} else {
			delete(s.Rules, key)
		}
		return errors.New("保存失败")
	}
	s.revision++
	return nil
}
func (s *server) share(w http.ResponseWriter, r *http.Request) {
	key, ok := strings.CutSuffix(r.PathValue("file"), ".srs")
	s.mu.Lock()
	row := s.Rules[key]
	online := s.Prefs.Sharing && row.Public
	s.mu.Unlock()
	if !ok || !slug.MatchString(key) || !online {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="`+key+`.srs"`)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("ETag", `"`+row.Revision+`"`)
	http.ServeContent(w, r, key, time.Time{}, bytes.NewReader(row.Binary))
}
