package fsx

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// UpdateKnownHosts 把 remote 在 known_hosts 里的记录替换为 key：先删该
// 主机的旧行，再追加新行。只在用户于连接模态看到指纹并显式确认后调用
// （未知主机的「信任并写入 known_hosts」，或密钥轮换的更新确认），是用户
// 显式授权的落盘，绝不在校验失败的默认路径上静默改用户文件。
//
// 行首匹配两种形态：明文 host 与 OpenSSH 哈希行（|1|salt|hash，对候选
// 主机名做 HMAC-SHA1 比对，哈希盐就在行里）。其它行原样保留。
func UpdateKnownHosts(path string, remote *Remote, key ssh.PublicKey) error {
	if path == "" {
		return errors.New("known_hosts 路径为空")
	}
	if remote == nil || remote.Host == "" || key == nil {
		return errors.New("更新 known_hosts 需要主机与公钥")
	}
	targets := hostPatterns(remote)

	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	mode := os.FileMode(0o600)
	if info, serr := os.Stat(path); serr == nil {
		mode = info.Mode().Perm()
	}
	var kept []string
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue
		}
		if !knownHostsLineIsHost(line, targets) {
			kept = append(kept, line)
		}
	}
	line := knownhosts.Line([]string{knownhosts.Normalize(remote.addr())}, key)
	kept = append(kept, line)
	if derr := os.MkdirAll(filepath.Dir(path), 0o700); derr != nil {
		return derr
	}
	return os.WriteFile(path, []byte(strings.Join(kept, "\n")+"\n"), mode)
}

// hostPatterns 是 remote 可能出现在 known_hosts 行首的全部形态。
func hostPatterns(remote *Remote) []string {
	host := remote.Host
	port := remote.Port
	if port == 0 {
		port = 22
	}
	if port == 22 {
		return []string{host, "[" + host + "]", "[" + host + "]:22"}
	}
	return []string{"[" + host + "]:" + strconv.Itoa(port)}
}

// knownHostsLineIsHost 判断一行 known_hosts 是否属于目标主机。
func knownHostsLineIsHost(line string, targets []string) bool {
	first := line
	if strings.HasPrefix(first, "@") {
		// @cert-authority / @revoked 标记行：host 字段在第二列
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return false
		}
		first = fields[1]
	} else {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			return false
		}
		first = fields[0]
	}
	if strings.HasPrefix(first, "|1|") {
		return hashedHostMatches(first, targets)
	}
	for _, t := range targets {
		// 逗号分隔的主机别名行（h1,h2 keytype key）：任一别名命中即
		// 属于目标主机——轮换确认时要整行摘除，不能按整字段漏配
		for _, name := range strings.Split(first, ",") {
			if name == t {
				return true
			}
		}
	}
	return false
}

// hashedHostMatches 解哈希行 |1|salt|hash：hash 是对候选主机名的
// HMAC-SHA1（盐即行内 salt），任一候选命中即属于目标主机。
func hashedHostMatches(first string, targets []string) bool {
	saltB64, hashB64, ok := strings.Cut(strings.TrimPrefix(first, "|1|"), "|")
	if !ok {
		return false
	}
	salt, err1 := base64.StdEncoding.DecodeString(saltB64)
	want, err2 := base64.StdEncoding.DecodeString(hashB64)
	if err1 != nil || err2 != nil {
		return false
	}
	for _, name := range targets {
		mac := hmac.New(sha1.New, salt)
		mac.Write([]byte(name))
		if hmac.Equal(mac.Sum(nil), want) {
			return true
		}
	}
	return false
}
