// Package fsx 是文件系统访问的传输抽象：浏览组件只依赖 FS 接口，
// 本地实现包一层 os.*，SSH 远程实现走同一接口（SFTP），组件代码不动。
// 路径一律 `/` 分隔的绝对路径字符串（与 git 输出、应用内路径同一口径）；
// 路径语义里与传输相关的部分（顶层集合、起始目录）归实现所有——远程实现
// 没有盘符；Parent 是纯字符串推导，与传输无关，做成包级函数共用。
package fsx

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Entry 是一层目录条目。Symlink 保留类型位：目录树与选择器按同一口径
// 跳过 symlink（不解析目标，防环），规则归调用方，本包只如实上报。
type Entry struct {
	Name    string
	IsDir   bool
	Symlink bool
}

// FS 是目录浏览与文件只读查看所需的最小传输面；方法按真实消费方增长，
// 不预支远程实现。
type FS interface {
	// Roots 返回可浏览的顶层路径集合（Windows 盘符 / POSIX 的 /）。
	Roots() []string
	// Home 返回浏览的默认起始目录（用户主目录）；取不到返回空串，
	// 调用方据此落到顶层根列表。
	Home() string
	// ReadDir 读一层条目；不排序不过滤，可见性与排序口径归调用方。
	ReadDir(dir string) ([]Entry, error)
	// ReadFile 读整个文件（只读查看用）。
	ReadFile(path string) ([]byte, error)
	// Stat 探测路径的存在与类型（打开的文件被外部删除后的会话收尾判定）。
	// 读不到返回错误；目录判定归调用方。
	Stat(path string) (os.FileInfo, error)
}

// Join 以 `/` 分隔拼路径；dir 为空（顶层）时根行本身就是完整路径。
func Join(dir, name string) string {
	if dir == "" {
		return name
	}
	return strings.TrimSuffix(dir, "/") + "/" + name
}

// Parent 推导上一层路径：`D:/a/b`→`D:/a`、`D:/a`→`D:/`、`D:/` 到顶层；
// POSIX `/a`→`/`、`/` 到顶层。UNC 前缀（//server/share）不特判：
// 推到无效层会由 ReadDir 报错，再上一级即回到根。包级纯函数：路径是
// `/` 分隔的字符串，推导规则与传输无关，实现与测试假对象共用。
func Parent(path string) (string, bool) {
	p := strings.TrimSuffix(path, "/")
	if p == "" {
		return "", false
	}
	i := strings.LastIndex(p, "/")
	if i < 0 {
		// 只剩卷根（`D:`）
		return "", false
	}
	parent := p[:i]
	if parent == "" {
		return "/", true
	}
	if strings.HasSuffix(parent, ":") {
		return parent + "/", true
	}
	return parent, true
}

// Local 是本地文件系统实现。
type Local struct{}

// NewLocal 返回本地实现。
func NewLocal() FS { return Local{} }

// Roots 枚举存在的盘符（A:/–Z:/）；POSIX 只有根 /。
func (Local) Roots() []string {
	if runtime.GOOS != "windows" {
		return []string{"/"}
	}
	var out []string
	for c := 'A'; c <= 'Z'; c++ {
		root := string(c) + ":/"
		if _, err := os.Stat(root); err == nil {
			out = append(out, root)
		}
	}
	return out
}

// Home 返回用户主目录（`/` 分隔）。
func (Local) Home() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.ToSlash(h)
}

// ReadDir 读一层条目，symlink 类型位如实带上。
func (Local) ReadDir(dir string) ([]Entry, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(entries))
	for _, e := range entries {
		out = append(out, Entry{
			Name:    e.Name(),
			IsDir:   e.IsDir(),
			Symlink: e.Type()&os.ModeSymlink != 0,
		})
	}
	return out, nil
}

// ReadFile 读整个文件。
func (Local) ReadFile(path string) ([]byte, error) { return os.ReadFile(path) }

// Stat 探测路径（跟随 symlink，与 os.Stat 同语义）。
func (Local) Stat(path string) (os.FileInfo, error) { return os.Stat(path) }
