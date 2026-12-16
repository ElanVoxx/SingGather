package main

import (
	"bytes"
	blockaes "crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/crypto/scrypt"
	"io"
	"net/http"
	"slices"
	"time"
)

const backupMagic = "SG-BACKUP-1\n"
const backupLimit = 32 << 20

type portable struct {
	Created time.Time       `json:"created"`
	Nodes   Nodes           `json:"nodes"`
	Prefs   Prefs           `json:"settings"`
	Rules   map[string]Rule `json:"rules"`
}

func (s *server) snapshot() portable {
	prefs := s.Prefs
	prefs.Entry = ""
	nodes := s.Nodes.clone()
	for _, n := range nodes {
		n.PendingHash, n.PendingUntil = "", 0
	}
	return portable{time.Now().UTC(), nodes, prefs, s.Rules}
}
func (p portable) summary() M {
	servers, public := 0, 0
	for _, n := range p.Nodes {
		if n.Role == "agent" {
			servers++
		}
	}
	for _, r := range p.Rules {
		if r.Public {
			public++
		}
	}
	return M{"created": p.Created, "servers": servers, "nodes": len(p.Nodes) - servers, "rules": len(p.Rules), "public": public, "secure": p.Prefs.Secure, "sharing": p.Prefs.Sharing}
}
func (p portable) check(port int) error {
	invalid := errors.New("备份内容不完整或格式不兼容")
	if p.Created.IsZero() || p.Nodes == nil || p.Rules == nil || len(p.Rules) > 100 || !slices.Contains([]int{1, 4, 8, 24}, p.Prefs.Hours) || !slices.Contains([]int{5, 10, 20}, p.Prefs.Attempts) || !slices.Contains([]int{5, 15, 30, 45}, p.Prefs.Idle) {
		return invalid
	}
	for name, r := range p.Rules {
		if name != r.Name || !slug.MatchString(name) || !bytes.HasPrefix(r.Binary, []byte("SRS")) || r.Revision == "" {
			return invalid
		}
	}
	for _, n := range p.Nodes {
		if n == nil || n.PendingHash != "" || n.PendingUntil != 0 || !slices.Contains([]string{"agent", "relay", "exit"}, n.Role) {
			return invalid
		}
		if n.Role == "agent" && n.Agent != "" || n.Role != "agent" && n.Agent == "" && n.Dual || n.ID == "local" && n.Role != "agent" {
			return invalid
		}
		if n.Agent == "local" && number(n.In, "listen_port") == port {
			return errors.New("备份中的本机节点占用了当前管理端口")
		}
	}
	if l := p.Prefs.Tabs; l != nil {
		slots := 1
		for _, n := range p.Nodes {
			if n.Role == "agent" {
				slots++
			}
		}
		if l.URL < 0 || l.URL >= slots || len(l.Rows) >= 64 {
			return invalid
		}
		for _, count := range l.Rows {
			if count < 0 || count > slots {
				return invalid
			}
			slots -= count
		}
	}
	return p.Nodes.valid()
}
func backupCipher(pass string, salt []byte) (cipher.AEAD, error) {
	key, err := scrypt.Key([]byte(pass), salt, 32768, 8, 1, 32)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	block, err := blockaes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
func sealBytes(plain []byte, pass string) ([]byte, error) {
	salt := make([]byte, 16)
	rand.Read(salt)
	aead, err := backupCipher(pass, salt)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	rand.Read(nonce)
	header := append([]byte(backupMagic), salt...)
	header = append(header, nonce...)
	if len(header)+len(plain)+aead.Overhead() > backupLimit {
		return nil, errors.New("加密备份超过 32 MiB 上限，请精简规则集后重试")
	}
	return aead.Seal(header, nonce, plain, []byte(backupMagic)), nil
}
func openBackup(data []byte, pass string) (portable, error) {
	var p portable
	invalid := errors.New("备份密码错误或文件损坏")
	if len(data) > backupLimit || len(data) < len(backupMagic)+16+12+16 || !bytes.HasPrefix(data, []byte(backupMagic)) {
		return p, invalid
	}
	data = data[len(backupMagic):]
	aead, err := backupCipher(pass, data[:16])
	if err != nil {
		return p, invalid
	}
	data = data[16:]
	n := aead.NonceSize()
	plain, err := aead.Open(nil, data[:n], data[n:], []byte(backupMagic))
	if err != nil {
		return p, invalid
	}
	defer clear(plain)
	dec := json.NewDecoder(bytes.NewReader(plain))
	dec.DisallowUnknownFields()
	if dec.Decode(&p) != nil || dec.Decode(new(any)) != io.EOF {
		return p, invalid
	}
	return p, nil
}
func stateDigest(state State) string {
	b, _ := json.Marshal(state)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func (s *server) backupAPI(w http.ResponseWriter, r *http.Request) {
	key, se := s.session(w, r, false)
	if !se.admin || se.csrf == "" || r.Header.Get("X-CSRF-Token") != se.csrf {
		fail(w, 403, "登录已失效，请重新登录")
		return
	}
	if !s.transfer.TryLock() {
		fail(w, 409, "已有备份任务，请稍后再试")
		return
	}
	defer s.transfer.Unlock()
	// Keep uploads bounded and in memory; never accept a database or an archive path.
	if err := r.ParseMultipartForm(backupLimit + 65536); err != nil {
		fail(w, 400, "无效上传，文件上限为 32 MiB")
		return
	}
	defer r.MultipartForm.RemoveAll()
	if !s.confirmPassword(w, r) {
		return
	}
	pass := r.PostFormValue("passphrase")
	if len(pass) < 12 || len(pass) > 512 {
		fail(w, 400, "备份密码需为 12 至 512 字节")
		return
	}
	action := r.PathValue("action")
	var p portable
	if action != "export" {
		file, _, e := r.FormFile("backup")
		if e != nil {
			fail(w, 400, "请选择 .sgbackup 文件")
			return
		}
		defer file.Close()
		data, e := io.ReadAll(io.LimitReader(file, backupLimit+1))
		if e != nil {
			fail(w, 400, "读取备份失败")
			return
		}
		p, e = openBackup(data, pass)
		if e != nil {
			fail(w, 400, e.Error())
			return
		}
		if e = p.check(s.port); e != nil {
			fail(w, 400, e.Error())
			return
		}
		if action != "preview" && (action != "restore" || r.PostFormValue("confirm") != "RESTORE" || r.PostFormValue("digest") != fmt.Sprintf("%x", sha256.Sum256(data))) {
			fail(w, 400, "请重新预览并确认恢复")
			return
		}
		if action == "preview" {
			s.mu.Lock()
			if s.sessions[key] != se {
				s.mu.Unlock()
				fail(w, 403, "请重新登录")
				return
			}
			before, err := json.Marshal(s.snapshot())
			current := stateDigest(s.State)
			s.mu.Unlock()
			if err != nil {
				fail(w, 500, "无法创建恢复前备份")
				return
			}
			defer clear(before)
			rollback, err := sealBytes(before, pass)
			if err != nil {
				fail(w, 500, "无法创建恢复前备份")
				return
			}
			out := p.summary()
			out["digest"] = fmt.Sprintf("%x", sha256.Sum256(data))
			out["current"] = current
			out["rollback"] = base64.StdEncoding.EncodeToString(rollback)
			jsonOut(w, out)
			return
		}
	}
	s.compiler.Lock()
	defer s.compiler.Unlock()
	s.mu.Lock()
	if s.sessions[key] != se {
		s.mu.Unlock()
		fail(w, 403, "请重新登录")
		return
	}
	if action == "restore" {
		defer s.mu.Unlock()
		if r.PostFormValue("current") != stateDigest(s.State) {
			fail(w, 409, "当前数据已变更，请重新预览并备份")
			return
		}
		p.Prefs.Entry = s.Prefs.Entry
		next := State{Nodes: p.Nodes, Rules: p.Rules, Prefs: p.Prefs, Password: s.Password}
		if e := next.persist(s.db, true); e != nil {
			fail(w, 500, "恢复失败，原数据未更改")
			return
		}
		s.State = next
		s.savedNodes = next.Nodes
		s.revision++
		clear(s.sessions)
		clear(s.tickets)
		clear(s.cache)
		clear(s.reports)
		s.latencyDirty = true
		s.events = []M{}
		select {
		case s.wake <- struct{}{}:
		default:
		}
		s.hub.notify("")
		jsonOut(w, M{"saved": true})
		return
	}
	plain, err := json.Marshal(s.snapshot())
	s.mu.Unlock()
	if err != nil {
		fail(w, 500, "备份失败")
		return
	}
	defer clear(plain)
	data, err := sealBytes(plain, pass)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="singgather.sgbackup"`)
	w.Write(data)
}
