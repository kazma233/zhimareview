package store

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// SSH 服务器档案的非秘密认证方式：keys 用 ~/.ssh 默认密钥，password 每次
// 连接重新输入密码（密码不落任何状态）。
const (
	SSHAuthKeys     = "keys"
	SSHAuthPassword = "password"
)

// sshServersMu 串行化 ssh_servers.json 的读写。
var sshServersMu sync.Mutex

// SSHServer 是一条保存的 SSH 服务器连接配置。结构上刻意没有密码字段：
// 非秘密配置可持久化，密码只存在于连接模态到本次建连调用之间。
type SSHServer struct {
	User string `json:"user"`
	Host string `json:"host"`
	Port int    `json:"port,omitempty"`
	Auth string `json:"auth"`
}

// NormalizeSSHServer 把档案收敛到规范形态：host 小写、默认端口归 22、
// 认证方式缺省/非法回落 keys、空白裁掉。身份与落盘共用这一份口径。
func NormalizeSSHServer(s SSHServer) SSHServer {
	s.User = strings.TrimSpace(s.User)
	s.Host = strings.ToLower(strings.TrimSpace(s.Host))
	if s.Port <= 0 {
		s.Port = 22
	}
	if s.Auth != SSHAuthPassword {
		s.Auth = SSHAuthKeys
	}
	return s
}

// SSHServerKey 返回规范化连接目标的身份 key（user@host:port）；与
// fsx.Remote 的展示格式不同，这里始终带规范端口，只用于档案查找与去重。
func SSHServerKey(user, host string, port int) string {
	n := NormalizeSSHServer(SSHServer{User: user, Host: host, Port: port})
	return n.User + "@" + net.JoinHostPort(n.Host, strconv.Itoa(n.Port))
}

// Key 返回档案的身份 key。
func (s SSHServer) Key() string {
	return SSHServerKey(s.User, s.Host, s.Port)
}

func cleanSSHServers(list []SSHServer) []SSHServer {
	out := make([]SSHServer, 0, len(list))
	seen := map[string]bool{}
	for _, s := range list {
		n := NormalizeSSHServer(s)
		if n.User == "" || n.Host == "" {
			continue
		}
		key := n.Key()
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, n)
	}
	return out
}

// LoadSSHServers 读取服务器档案；文件缺失或损坏返回 nil（降级为空列表，
// 不影响入口页与已有最近目录）。非法条目在读取时清洗并去重。
func LoadSSHServers(dir string) []SSHServer {
	sshServersMu.Lock()
	defer sshServersMu.Unlock()
	data, err := os.ReadFile(filepath.Join(dir, "ssh_servers.json"))
	if err != nil {
		return nil
	}
	var list []SSHServer
	if err := json.Unmarshal(data, &list); err != nil {
		return nil
	}
	return cleanSSHServers(list)
}

// SaveSSHServers 持久化服务器档案（0600，临时文件 + rename 原子替换）。
// 空列表写回 `[]`，删除最后一条不会让旧记录在下次启动复活。
func SaveSSHServers(dir string, list []SSHServer) error {
	sshServersMu.Lock()
	defer sshServersMu.Unlock()
	clean := cleanSSHServers(list)
	data, err := json.Marshal(clean)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "ssh_servers.json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		// Windows 的 rename 不能覆盖已存在目标：退化为先删后改名，
		// 失败时清理临时文件，避免留下半截新文件。
		if rmErr := os.Remove(path); rmErr != nil && !os.IsNotExist(rmErr) {
			_ = os.Remove(tmp)
			return err
		}
		if err2 := os.Rename(tmp, path); err2 != nil {
			_ = os.Remove(tmp)
			return err2
		}
	}
	return nil
}

// UpsertSSHServer 按规范化目标新增或更新档案：同目标原位替换（含认证方式
// 变化），不存在则追加，保持其余顺序。
func UpsertSSHServer(list []SSHServer, s SSHServer) []SSHServer {
	n := NormalizeSSHServer(s)
	if n.User == "" || n.Host == "" {
		return cleanSSHServers(list)
	}
	clean := cleanSSHServers(list)
	for i := range clean {
		if clean[i].Key() == n.Key() {
			clean[i] = n
			return clean
		}
	}
	return append(clean, n)
}

// RemoveSSHServer 按身份 key 移除一条档案；不存在时返回等价列表。
func RemoveSSHServer(list []SSHServer, key string) []SSHServer {
	clean := cleanSSHServers(list)
	out := make([]SSHServer, 0, len(clean))
	for _, s := range clean {
		if s.Key() != key {
			out = append(out, s)
		}
	}
	return out
}
