package main

import (
	"os"
	"strings"
	"testing"

	"zhimareview/internal/fsx"
)

// e2eSplitHostPort 拆 "host:port"（应用层 E2E 本地助手）。
func e2eSplitHostPort(addr string) (string, int, bool) {
	i := strings.LastIndex(addr, ":")
	if i < 0 {
		return addr, 0, false
	}
	port := 0
	for _, r := range addr[i+1:] {
		if r < '0' || r > '9' {
			return addr, 0, false
		}
		port = port*10 + int(r-'0')
	}
	return addr[:i], port, true
}

// 应用层远程 git 全链路（真实 sshd）：连接 → 远程发现 → 改动模型 →
// 文件查看 → 轮询。环境变量门控同 fsx/git 的 E2E（runbook 见
// docs/runbooks/ssh-e2e-server.md），ROOT 指向 /home/tester/e2e-root。
func TestE2ERemoteWorkspace(t *testing.T) {
	addr := os.Getenv("ZHIMA_SSH_E2E_ADDR")
	user := os.Getenv("ZHIMA_SSH_E2E_USER")
	password := os.Getenv("ZHIMA_SSH_E2E_PASSWORD")
	root := strings.TrimSuffix(strings.TrimSpace(os.Getenv("ZHIMA_SSH_E2E_ROOT")), "/")
	if addr == "" || user == "" || password == "" || root == "" {
		t.Skip("ZHIMA_SSH_E2E_* not set")
	}
	host, port, ok := e2eSplitHostPort(addr)
	if !ok {
		t.Fatalf("bad addr %q", addr)
	}
	spec := "ssh://" + user + "@" + addr + root

	ws := newWorkspace(nil)
	ws.dialRemote = func(r *fsx.Remote, pass string, trust bool) (fsx.FS, error) {
		// 真实拨号：第一次重连空密码（密码型远程按设计失败）→ 模态；
		// 第二次带用户输入的密码 → 成功。known_hosts 走 keyscan 产物
		return fsx.Dial(r, pass, trust, os.Getenv("ZHIMA_SSH_E2E_KNOWNHOSTS"))
	}
	t.Cleanup(ws.stopWatch)
	ws.chooseDir(spec)

	// 第一段：密钥重连失败 → 自动开连接模态（目标预填、pendingRoot）
	if ws.mode != "pick" || !ws.connect.open {
		t.Fatalf("mode = %q modal = %v, want retry modal after key-auth failure", ws.mode, ws.connect.open)
	}
	if ws.connect.target != user+"@"+addr {
		t.Errorf("target = %q, want prefilled", ws.connect.target)
	}
	if ws.connect.pendingRoot != spec {
		t.Errorf("pendingRoot = %q, want %s", ws.connect.pendingRoot, spec)
	}

	// 第二段：输入密码连接 → 直达目标根
	ws.connect.pass = password
	ws.connectRemote()
	if ws.connect.open {
		t.Fatal("modal should close after successful retry")
	}
	if ws.mode != "work" || ws.root != spec {
		t.Fatalf("mode = %q root = %q, want work at %s", ws.mode, ws.root, spec)
	}
	if len(ws.repos) != 1 || ws.repos[0].Rel != "proj" {
		t.Fatalf("repos = %+v, want e2e-root/proj", ws.repos)
	}
	projRepo := ws.repos[0]

	// 改动模型：README.md 未暂存修改（porcelain 经远程 exec）
	var readmeMod bool
	for _, c := range ws.changes {
		if c.RepoPath == projRepo.Path && c.Path == "README.md" && c.Section == "unstaged" {
			readmeMod = true
		}
	}
	if !readmeMod {
		t.Fatalf("changes = %+v, want unstaged README.md in proj", ws.changes)
	}

	// 目录树经远程 SFTP 加载（缓存键带规格前缀）
	if entries := ws.dirs.cache[spec]; len(entries) == 0 || entries[0].name != "proj" {
		t.Errorf("dir cache = %+v, want root listing", ws.dirs.cache[spec])
	}

	// 文件查看：README.md 经远程读回（diff 的「查看」入口同通道）
	ws.openFile(spec + "/proj/README.md")
	if ws.dirs.file == nil || ws.dirs.file.kind != "text" {
		t.Fatalf("file view = %+v, want text", ws.dirs.file)
	}
	if !strings.Contains(ws.dirs.file.content, "modified") {
		t.Errorf("content = %q, want modified README", ws.dirs.file.content)
	}

	// diff：未暂存改动的两侧（旧侧远程对象、新侧远程工作区读取）
	if ws.changeForAbs(spec+"/proj/README.md") == nil {
		t.Fatal("changeForAbs should find the README change")
	}

	// 轮询一轮（真实 SFTP/exec 都在链路上）：不改状态、不报错
	ws.pollRefresh(spec)
	if ws.mode != "work" {
		t.Errorf("mode = %q after poll, want work", ws.mode)
	}

	// 退出清理（真实卸载路径：标签页/窗口关闭走 closeTransport）：
	// 连接注销后不再可达
	ws.stopWatch()
	ws.closeTransport()
	if fsx.RemoteConn(&fsx.Remote{User: user, Host: host, Port: port}) != nil {
		t.Error("conn should be unregistered after close")
	}
}
