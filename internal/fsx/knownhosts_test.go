package fsx

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zhimareview/internal/sshtest"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func ed25519Pub(t *testing.T) ssh.PublicKey {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return signer.PublicKey()
}

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

// 记录不符：known_hosts 里是另一把公钥，错误带新旧指纹与出示的密钥本体
// （连接模态的二次确认与更新流程都靠这三个值）。
func TestSSHHostKeyMismatchFingerprints(t *testing.T) {
	setSSHDir(t, t.TempDir())
	addr, hostKey := sshtest.StartServer(t, "pw", nil)
	kh := filepath.Join(t.TempDir(), "known_hosts")
	oldPub := sshtest.ClientKey(t, t.TempDir(), "id_ed25519")
	if err := os.WriteFile(kh, []byte(knownhosts.Line([]string{addr}, oldPub)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	host, port := sshtest.SplitHostPort(t, addr)

	_, err := Dial(&Remote{User: "u", Host: host, Port: port}, "pw", false, kh)
	var hme *HostKeyMismatchError
	if !errors.As(err, &hme) {
		t.Fatalf("err = %v, want HostKeyMismatchError", err)
	}
	if hme.Recorded != ssh.FingerprintSHA256(oldPub) {
		t.Errorf("recorded = %q, want %q", hme.Recorded, ssh.FingerprintSHA256(oldPub))
	}
	if hme.Fingerprint != ssh.FingerprintSHA256(hostKey) {
		t.Errorf("presented = %q, want %q", hme.Fingerprint, ssh.FingerprintSHA256(hostKey))
	}
	if hme.Key == nil {
		t.Error("presented key should be carried for the update flow")
	}
}

// UpdateKnownHosts：删掉目标主机的明文与哈希旧记录（含同主机
// @cert-authority 行），追加新行，其它主机与标记行原样保留。
func TestUpdateKnownHosts(t *testing.T) {
	newKey := ed25519Pub(t)
	oldKey := ed25519Pub(t)
	otherKey := ed25519Pub(t)

	kh := filepath.Join(t.TempDir(), "known_hosts")
	content := strings.Join([]string{
		knownhosts.Line([]string{"[otherhost]:2222"}, otherKey),
		knownhosts.Line([]string{"[127.0.0.1]:2222"}, oldKey), // 明文旧记录
		hashedHostLine("[127.0.0.1]:2222", oldKey),            // 哈希旧记录
		"@cert-authority [127.0.0.1]:2222 " + newKey.Type() + " " + b64(newKey.Marshal()),
		"@cert-authority otherhost " + newKey.Type() + " " + b64(newKey.Marshal()),
	}, "\n") + "\n"
	if err := os.WriteFile(kh, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	remote := &Remote{User: "u", Host: "127.0.0.1", Port: 2222}
	if err := UpdateKnownHosts(kh, remote, newKey); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(kh)
	if err != nil {
		t.Fatal(err)
	}
	var hasOther, hasCANewOther, hasNew, hasOldTarget, hasCAOldTarget bool
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		hostField := fields[0]
		if strings.HasPrefix(hostField, "@") && len(fields) > 1 {
			hostField = fields[1]
		}
		isTarget := hostField == "[127.0.0.1]:2222"
		if strings.HasPrefix(hostField, "|1|") {
			// 哈希行按盐归属判定
			isTarget = hashedHostMatches(hostField, hostPatterns(remote))
		}
		isOld := lineHasKey(line, oldKey)
		isNew := lineHasKey(line, newKey)
		switch {
		case isTarget && isOld:
			hasOldTarget = true
		case isTarget && isNew && strings.HasPrefix(hostField, "@"):
			hasCAOldTarget = true
		case isTarget && isNew:
			hasNew = true
		case !isTarget && isNew && strings.HasPrefix(line, "@"):
			hasCANewOther = true
		case !isTarget:
			hasOther = true
		}
	}
	if !hasOther || !hasCANewOther {
		t.Errorf("unrelated lines should survive: other=%v caOther=%v", hasOther, hasCANewOther)
	}
	if hasOldTarget || hasCAOldTarget {
		t.Errorf("stale target entries should be removed: old=%v ca=%v", hasOldTarget, hasCAOldTarget)
	}
	if !hasNew {
		t.Errorf("new entry missing:\n%s", data)
	}
	// 更新后的文件仍可被解析（knownhosts 侧健全性）
	if _, err := knownhosts.New(kh); err != nil {
		t.Errorf("updated file unparsable: %v", err)
	}
}

// lineHasKey 判断行内是否携带指定公钥（逐字段按 base64 解码比对）。
func lineHasKey(line string, key ssh.PublicKey) bool {
	want := string(key.Marshal())
	for _, f := range strings.Fields(line) {
		if blob, err := base64.StdEncoding.DecodeString(f); err == nil && string(blob) == want {
			return true
		}
	}
	return false
}

// 逗号分隔的主机别名行：目标主机是别名之一时整行也要被摘除，否则
// 轮换确认后旧记录残留、新旧并存。
func TestUpdateKnownHostsCommaAlias(t *testing.T) {
	newKey := ed25519Pub(t)
	oldKey := ed25519Pub(t)
	kh := filepath.Join(t.TempDir(), "known_hosts")
	content := "old.example.com,other.example.com " + oldKey.Type() + " " + b64(oldKey.Marshal()) + "\n" +
		"other.example.com " + oldKey.Type() + " " + b64(oldKey.Marshal()) + "\n"
	if err := os.WriteFile(kh, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	remote := &Remote{User: "u", Host: "old.example.com"}
	if err := UpdateKnownHosts(kh, remote, newKey); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(kh)
	if err != nil {
		t.Fatal(err)
	}
	var hasStaleAlias, hasNew bool
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		for _, name := range strings.Split(fields[0], ",") {
			if name == "old.example.com" && lineHasKey(line, oldKey) {
				hasStaleAlias = true
			}
		}
		if lineHasKey(line, newKey) {
			hasNew = true
		}
	}
	if hasStaleAlias {
		t.Errorf("stale alias line should be removed:\n%s", data)
	}
	if !hasNew {
		t.Errorf("new record missing:\n%s", data)
	}
}

// hashedHostLine 构造一行 OpenSSH 哈希记录（|1|salt|hash，盐随机）。
func hashedHostLine(name string, key ssh.PublicKey) string {
	salt := make([]byte, 20)
	if _, err := rand.Read(salt); err != nil {
		panic(err)
	}
	mac := hmac.New(sha1.New, salt)
	mac.Write([]byte(name))
	return "|1|" + b64(salt) + "|" + b64(mac.Sum(nil)) + " " + key.Type() + " " + b64(key.Marshal())
}
