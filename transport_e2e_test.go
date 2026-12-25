package main

import (
	"os"
	"strings"
	"testing"

	"zhimareview/internal/fsx"
	"zhimareview/internal/sshtest"
)

// e2eSplitHostPort 拆 "host:port"（应用层 E2E 本地助手）。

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
	host, port := sshtest.SplitHostPort(t, addr)
	spec := "ssh://" + user + "@" + addr + root

	ws := newWorkspace(nil)
	ws.dialRemote = func(r *fsx.Remote, pass string, trust bool) (fsx.FS, error) {
		// 真实拨号：第一次重连空密码（密码型远程按设计失败）→ 模态；
		// 第二次带用户输入的密码 → 成功。known_hosts 走 keyscan 产物。
		// 失败必须回 nil 接口：直接 return fsx.Dial(...) 会把 (nil *SSH)
		// 装箱成非 nil 接口，作废路径对 nil 接收者调 Close 会崩。
		conn, err := fsx.Dial(r, pass, trust, os.Getenv("ZHIMA_SSH_E2E_KNOWNHOSTS"))
		if err != nil {
			return nil, err
		}
		return conn, nil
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
	// 目录树只在左栏切到文件视图时激活；默认 diff 视图不发起目录读取。
	ws.setLeftView(leftViewFiles)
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

	// 文件查看：无改动的 src/main.go 经远程读回（带改动的 README.md
	// 按新分流从文件列表进入 diff，不走只读查看）
	ws.openFile(spec + "/proj/src/main.go")
	if ws.dirs.file == nil || ws.dirs.file.kind != "text" {
		t.Fatalf("file view = %+v, want text", ws.dirs.file)
	}
	if !strings.Contains(ws.dirs.file.content, "one") {
		t.Errorf("content = %q, want main.go content", ws.dirs.file.content)
	}

	// diff：README.md 未暂存改动的两侧（旧侧远程对象、新侧远程工作区读取）
	if ws.changeForAbs(spec+"/proj/README.md") == nil {
		t.Fatal("changeForAbs should find the README change")
	}
	ws.openFile(spec + "/proj/README.md")
	if ws.diffv.open == nil || ws.diffv.sides == nil || !strings.Contains(ws.diffv.sides.newValue, "modified") {
		t.Fatalf("changed README should open diff with new side: open=%+v sides=%+v", ws.diffv.open, ws.diffv.sides)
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
