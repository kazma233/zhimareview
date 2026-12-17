package fsx

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// ReadDir 返回全部条目并带类型位；symlink 位置由调用方决定如何用。
func TestFSLocalReadDir(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	for _, name := range []string{"zdir", "adir", ".git"} {
		if err := os.MkdirAll(root+"/"+name, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(root+"/file.txt", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := root + "/link"
	if err := os.Symlink(root+"/adir", link); err == nil {
		// Windows 无特权时 symlink 可能失败；成功才验证类型位
		t.Cleanup(func() { os.Remove(link) })
	}

	entries, err := NewLocal().ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Entry{}
	for _, e := range entries {
		byName[e.Name] = e
	}
	if !byName["adir"].IsDir || !byName["zdir"].IsDir {
		t.Errorf("dirs not flagged: %+v", entries)
	}
	if byName["file.txt"].IsDir {
		t.Errorf("non-dir flagged: %+v", entries)
	}
	if !byName[".git"].IsDir {
		t.Errorf(".git should report honestly: %+v", entries)
	}
	if e, ok := byName["link"]; ok && !e.Symlink {
		t.Errorf("symlink bit missing: %+v", e)
	}

	if _, err := NewLocal().ReadDir(root + "/missing"); err == nil {
		t.Error("missing dir should error")
	}
}

func TestFSLocalParent(t *testing.T) {
	cases := []struct {
		in    string
		out   string
		hasUp bool
	}{
		{"D:/a/b", "D:/a", true},
		{"D:/a", "D:/", true},
		{"D:/", "", false},
		{"D:", "", false},
		{"/srv/x", "/srv", true},
		{"/srv", "/", true},
		{"/", "", false},
		{"", "", false},
	}
	for _, c := range cases {
		out, up := Parent(c.in)
		if up != c.hasUp || out != c.out {
			t.Errorf("Parent(%q) = %q,%v; want %q,%v", c.in, out, up, c.out, c.hasUp)
		}
	}
}

// 根集合非空且形状正确：Windows 是存在的盘符（X:/），POSIX 是 /。
func TestFSLocalRoots(t *testing.T) {
	roots := NewLocal().Roots()
	if len(roots) == 0 {
		t.Fatal("roots empty")
	}
	if runtime.GOOS == "windows" {
		for _, r := range roots {
			if !strings.HasSuffix(r, ":/") {
				t.Errorf("root %q not a drive path", r)
			}
			if _, err := os.Stat(r); err != nil {
				t.Errorf("root %q not readable: %v", r, err)
			}
		}
	} else if roots[0] != "/" {
		t.Errorf("posix root = %q, want /", roots[0])
	}
}

// Home 是可用路径且为 `/` 分隔；真不可用时（极少）允许空串。
func TestFSLocalHome(t *testing.T) {
	home := NewLocal().Home()
	if home == "" {
		return
	}
	if strings.Contains(home, "\\") {
		t.Errorf("home %q not slash-separated", home)
	}
	if _, err := os.Stat(home); err != nil {
		t.Errorf("home %q not statable: %v", home, err)
	}
}

// ReadFile 返回文件字节；不存在的路径报错。
func TestFSLocalReadFile(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	if err := os.WriteFile(root+"/a.txt", []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	data, err := NewLocal().ReadFile(root + "/a.txt")
	if err != nil || string(data) != "hello" {
		t.Errorf("ReadFile = %q, %v; want hello", data, err)
	}
	if _, err := NewLocal().ReadFile(root + "/missing"); err == nil {
		t.Error("missing file should error")
	}
}

func TestFSJoin(t *testing.T) {
	cases := []struct{ dir, name, want string }{
		{"D:/a", "sub", "D:/a/sub"},
		{"D:/", "sub", "D:/sub"},
		{"", "C:/", "C:/"},
		{"/srv", "x", "/srv/x"},
	}
	for _, c := range cases {
		if got := Join(c.dir, c.name); got != c.want {
			t.Errorf("Join(%q,%q) = %q, want %q", c.dir, c.name, got, c.want)
		}
	}
}
