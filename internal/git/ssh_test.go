package git

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"zhimareview/internal/fsx"
	"zhimareview/internal/sshtest"
)

// remoteGitEnv 起进程内 SSH 服务器（密码认证，沙箱映射：客户端 POSIX
// 路径落到本机沙箱），建一条连接注册进注册表；spec 把 POSIX 远程路径
// 包成 ssh:// 规格，沙箱根供测试放夹具文件。连接随测试结束注销并关闭。
func remoteGitEnv(t *testing.T) (spec func(p string) string, sandbox string) {
	t.Helper()
	addr, _, sandbox := sshtest.StartSandboxServer(t, "pw", nil)
	host, port := sshtest.SplitHostPort(t, addr)
	conn, err := fsx.Dial(&fsx.Remote{User: "u", Host: host, Port: port}, "pw", true, "")
	if err != nil {
		t.Fatal(err)
	}
	fsx.RegisterRemote(conn)
	t.Cleanup(func() {
		fsx.UnregisterRemote(conn)
		conn.Close()
	})
	return func(p string) string {
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		return fmt.Sprintf("ssh://u@%s:%d%s", host, port, p)
	}, sandbox
}

// gitInitAt 在 dir 建一个带提交的仓库（git 层测试的本地夹具）。
func gitInitAt(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "base.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.name", "t"},
		{"config", "user.email", "t@t"},
		{"config", "core.autocrlf", "false"},
		{"add", "."},
		{"commit", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// Run 路由：ssh:// 规格目录在远程执行，porcelain 输出与本地一致；
// 未注册连接给出可读错误。
func TestRemoteRunStatus(t *testing.T) {
	spec, sandbox := remoteGitEnv(t)
	repo := filepath.Join(sandbox, "repo")
	gitInitAt(t, repo)
	if err := os.WriteFile(filepath.Join(repo, "mod.txt"), []byte("mod\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := ReadStatus(spec("/repo"))
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if st.Branch != "main" {
		t.Errorf("branch = %q, want main", st.Branch)
	}
	found := false
	for _, f := range st.Untracked {
		if f.Path == "mod.txt" {
			found = true
		}
	}
	if !found {
		t.Errorf("untracked = %+v, want mod.txt", st.Untracked)
	}
}

// 未注册连接：错误可读（不带堆栈噪声）。
func TestRemoteRunNoConn(t *testing.T) {
	_, err := Run("ssh://u@missing.example:22/x", "status")
	if err == nil || !strings.Contains(err.Error(), "远程未连接") {
		t.Errorf("err = %v, want 未连接 error", err)
	}
}

// 注册表命中调试：注册后按规格查连接应命中（RemoteConn 语义回归）。
func TestRegistryLookupAfterDial(t *testing.T) {
	addr, _ := sshtest.StartServer(t, "pw", nil)
	host, port := sshtest.SplitHostPort(t, addr)
	conn, err := fsx.Dial(&fsx.Remote{User: "u", Host: host, Port: port}, "pw", true, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	fsx.RegisterRemote(conn)
	r, _, perr := fsx.ParseRoot(fmt.Sprintf("ssh://u@%s:%d/x", host, port))
	if perr != nil || r == nil {
		t.Fatal("spec should parse")
	}
	t.Logf("r=%+v conn=%p", r, conn)
	got := fsx.RemoteConn(r)
	if got == nil {
		t.Fatal("RemoteConn should find the registered conn")
	}
	if got != conn {
		t.Fatal("RemoteConn should return the same conn")
	}
}

// 仓库发现的纯逻辑：find 输出解析与就近仓库祖先过滤（真实 find 执行
// 由 WSL E2E 覆盖，Windows 夹具没有 POSIX find）。
func TestFindReposPure(t *testing.T) {
	out := strings.Join([]string{
		"./.git",
		"./.gitignore",
		"./sub/.git",
		"./sub/deep/.git",
		"./node_modules/pkg/.git",
		"./.hidden/x/.git",
	}, "\n") + "\n"
	got := parseFindCandidates(out)
	// .gitignore 不是 .git 条目；node_modules/.hidden 的候选仍然出现在
	// 解析结果里（剪枝在 find 侧做，解析只认 .git 条目）
	want := []string{"", "sub", "sub/deep", "node_modules/pkg", ".hidden/x"}
	if !slices.Equal(got, want) {
		t.Errorf("parseFindCandidates = %v, want %v", got, want)
	}

	// 就近仓库祖先过滤：根仓库不挡后代，非根仓库挡住其内部
	kept := keepTopRels([]string{"", "sub", "sub/deep", "child"})
	if !slices.Equal(kept, []string{"", "sub", "child"}) {
		t.Errorf("keepTopRels = %v, want [\"\", sub, child]", kept)
	}
	// 剪枝参数：根目录不被点名（mindepth）、点目录与依赖目录剪除、
	// 以 -print 收尾；命令名 find 由 findReposRemote 提供
	args := findPruneArgs()
	if args[0] == "find" || args[len(args)-1] != "-print" {
		t.Errorf("findPruneArgs = %v", args)
	}
}

// 仓库规格拼接：根仓库（rel 空）直接用根规格，不产生尾斜杠——本地
// Repo.Path 无尾斜杠，两端同一语义（下游 abs 拼接不出现 //file）。
func TestRemoteRepoPath(t *testing.T) {
	if got := remoteRepoPath("ssh://u@h/srv/proj", ""); got != "ssh://u@h/srv/proj" {
		t.Errorf("remoteRepoPath(root) = %q, want spec without trailing slash", got)
	}
	if got := remoteRepoPath("ssh://u@h/srv/proj", "sub"); got != "ssh://u@h/srv/proj/sub" {
		t.Errorf("remoteRepoPath(sub) = %q, want spec/sub", got)
	}
}

// 工作区文件读写走远程 SFTP：读存在/缺失、写回、删除、重复删除；
// 二进制内容（NUL 字节）经 string 原样往返（diff 二进制新侧的读法）。
func TestRemoteWorktreeFileOps(t *testing.T) {
	spec, sandbox := remoteGitEnv(t)
	repo := filepath.Join(sandbox, "repo")
	gitInitAt(t, repo)

	if data, ok, err := ReadWorktreeFile(spec("/repo"), "base.txt"); err != nil || !ok || data != "base\n" {
		t.Errorf("ReadWorktreeFile = %q,%v,%v; want base", data, ok, err)
	}
	if _, ok, err := ReadWorktreeFile(spec("/repo"), "missing.txt"); ok || err != nil {
		t.Errorf("missing: ok=%v err=%v, want false,nil", ok, err)
	}
	// 二进制内容（NUL）原样往返：loadSides 的二进制新侧走这条通道
	bin := "\x00\x01\x89PNG\r\n\x1a\n"
	if err := WriteWorktreeFile(spec("/repo"), "bin.dat", bin); err != nil {
		t.Fatal(err)
	}
	if data, ok, err := ReadWorktreeFile(spec("/repo"), "bin.dat"); err != nil || !ok || data != bin {
		t.Errorf("binary round-trip = %d bytes,ok=%v,err=%v; want %d bytes", len(data), ok, err, len(bin))
	}

	if err := WriteWorktreeFile(spec("/repo"), "new.txt", "written\n"); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(repo, "new.txt")); err != nil || string(data) != "written\n" {
		t.Errorf("local read = %q, %v", data, err)
	}
	if err := RemoveWorktreeFile(spec("/repo"), "new.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repo, "new.txt")); !os.IsNotExist(err) {
		t.Error("file should be removed")
	}
	if err := RemoveWorktreeFile(spec("/repo"), "already-gone.txt"); err != nil {
		t.Errorf("remove missing = %v, want nil", err)
	}
}

// 远程写回与还原：修改工作区文件 → RestoreFiles（git checkout --）→
// 内容回到 HEAD 版本；整文件还原（WriteWorktreeFile）与删除走 SFTP。
func TestRemoteRestoreWrite(t *testing.T) {
	spec, sandbox := remoteGitEnv(t)
	repo := filepath.Join(sandbox, "repo")
	gitInitAt(t, repo)
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := RestoreFiles(spec("/repo"), []string{"base.txt"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(repo, "base.txt"))
	if err != nil || string(data) != "base\n" {
		t.Errorf("restored = %q, %v; want base", data, err)
	}

	// 整文件还原通道：写 + 删（未跟踪文件的还原语义）
	if err := WriteWorktreeFile(spec("/repo"), "untracked.txt", "x\n"); err != nil {
		t.Fatal(err)
	}
	if err := RemoveWorktreeFile(spec("/repo"), "untracked.txt"); err != nil {
		t.Fatal(err)
	}
	if _, serr := os.Stat(filepath.Join(repo, "untracked.txt")); !os.IsNotExist(serr) {
		t.Error("untracked file should be removed")
	}
}

// 远程写命令经写互斥与退避（runWriteGit）：staging 后 porcelain 进入
// staged 区。
func TestRemoteRunWrite(t *testing.T) {
	spec, sandbox := remoteGitEnv(t)
	repo := filepath.Join(sandbox, "repo")
	gitInitAt(t, repo)
	if err := os.WriteFile(filepath.Join(repo, "mod.txt"), []byte("mod\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := runWriteGit(spec("/repo"), "add", "-A"); err != nil {
		t.Fatal(err)
	}
	st, err := ReadStatus(spec("/repo"))
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Staged) == 0 || st.Staged[0].Path != "mod.txt" {
		t.Errorf("staged = %+v, want mod.txt", st.Staged)
	}
}

// 远程撤销暂存（UnstageFiles → reset）：index 回 HEAD，工作区不动，
// 文件回到未暂存区。
func TestRemoteRunUnstage(t *testing.T) {
	spec, sandbox := remoteGitEnv(t)
	repo := filepath.Join(sandbox, "repo")
	gitInitAt(t, repo)
	if err := os.WriteFile(filepath.Join(repo, "mod.txt"), []byte("mod\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runWriteGit(spec("/repo"), "add", "-A"); err != nil {
		t.Fatal(err)
	}

	if err := UnstageFiles(spec("/repo"), []string{"mod.txt"}); err != nil {
		t.Fatal(err)
	}
	st, err := ReadStatus(spec("/repo"))
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Staged) != 0 {
		t.Errorf("staged = %+v, want empty after unstage", st.Staged)
	}
	found := false
	for _, f := range st.Untracked {
		if f.Path == "mod.txt" {
			found = true
		}
	}
	if !found {
		t.Errorf("untracked = %+v, want mod.txt back unstaged", st.Untracked)
	}
}

// index.lock 撞锁退避（runWriteGit）：外部持锁时写命令重试，锁及时
// 释放则重试成功；始终持锁则在有限次尝试后带 index.lock 错误返回。
func TestWriteGitLockBackoff(t *testing.T) {
	spec, sandbox := remoteGitEnv(t)
	repo := filepath.Join(sandbox, "repo")
	gitInitAt(t, repo)
	if err := os.WriteFile(filepath.Join(repo, "mod.txt"), []byte("mod\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(repo, ".git", "index.lock")

	// 持锁 100ms 后释放：第一次尝试撞锁，退避后重试成功
	if err := os.WriteFile(lock, []byte("held"), 0o644); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		os.Remove(lock)
	}()
	if _, err := runWriteGit(spec("/repo"), "add", "-A"); err != nil {
		t.Fatalf("write should succeed after lock release: %v", err)
	}

	// 锁不放：有限次尝试后失败，错误带 index.lock（不是静默挂起）
	if err := os.WriteFile(lock, []byte("held"), 0o644); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(lock)
	_, err := runWriteGit(spec("/repo"), "add", "-A")
	if err == nil || !strings.Contains(err.Error(), "index.lock") {
		t.Fatalf("err = %v, want index.lock failure after retries", err)
	}
}

// 远程搜索路由（切片 3）：SearchNames/SearchContents 经 ssh:// 前缀
// 走远程 exec，porcelain 输出与本地同一解析。
func TestRemoteRunSearch(t *testing.T) {
	spec, sandbox := remoteGitEnv(t)
	repo := filepath.Join(sandbox, "repo")
	gitInitAt(t, repo)
	if err := os.MkdirAll(filepath.Join(repo, "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "deep", "a.txt"), []byte("hello needle world\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "b.txt"), []byte("untracked needle here\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	names := SearchNamesContext(context.Background(), spec("/repo"), "deep")
	if len(names) != 1 || names[0] != "deep/a.txt" {
		t.Errorf("names = %v, want deep/a.txt via remote exec", names)
	}
	hits := SearchContentsContext(context.Background(), spec("/repo"), "needle")
	if len(hits) != 2 {
		t.Fatalf("hits = %+v, want 2 lines (tracked + untracked) via remote exec", hits)
	}
}

// 远程搜索可取消：内容搜索在途（夹具慢钩子制造窗口）时取消 ctx，搜索
// 立即返回空而不是等命令跑完——RunContext 的 ctx 经 runRemote 传到
// SSH.Output 关闭 session，本地搜索的取消语义延伸到远程。
func TestRemoteSearchCancel(t *testing.T) {
	spec, sandbox := remoteGitEnv(t)
	repo := filepath.Join(sandbox, "repo")
	gitInitAt(t, repo)
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("zzslow needle here\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	restore := sshtest.SetSlowExec("zzslow-needle", 2*time.Second)
	defer restore()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	hits := SearchContentsContext(ctx, spec("/repo"), "zzslow-needle")
	elapsed := time.Since(start)
	if len(hits) != 0 {
		t.Errorf("hits = %+v, want none after cancel", hits)
	}
	if elapsed >= 2*time.Second {
		t.Errorf("search returned after %v, want prompt return after cancel", elapsed)
	}
}

// 远程 ShowObject 的探测命令执行失败（SSH 拒绝/传输错误）必须返回错误，
// 不能被当成「对象不存在」返回 found=false 空内容——上层据此区分旧侧
// 空内容与读取失败。对象确实不存在仍是 found=false, err=nil。
func TestRemoteShowObjectReportsExecFailure(t *testing.T) {
	spec, sandbox := remoteGitEnv(t)
	repo := filepath.Join(sandbox, "repo")
	gitInitAt(t, repo)

	restore := sshtest.SetExecFailure("cat-file")
	_, found, err := ShowObject(spec("/repo"), ":0", "base.txt")
	restore()
	if err == nil || found {
		t.Fatalf("ShowObject with rejected exec: found=%v err=%v, want error", found, err)
	}

	content, found, err := ShowObject(spec("/repo"), ":0", "base.txt")
	if err != nil || !found || content != "base\n" {
		t.Fatalf("ShowObject after recovery = %q,%v,%v; want base", content, found, err)
	}
	if _, found, err := ShowObject(spec("/repo"), ":0", "missing.txt"); err != nil || found {
		t.Errorf("missing object: found=%v err=%v, want false nil", found, err)
	}
}

// SFTP NoSuchFile 等价本地 NotExist：直接对夹具验证一次（ReadWorktreeFile
// 的 not-exist 分支依赖它）。
func TestSftpNoSuchFile(t *testing.T) {
	// 构造：通过 fsx.Dial 的连接读一个不存在的文件
	addr, _ := sshtest.StartServer(t, "pw", nil)
	host, port := sshtest.SplitHostPort(t, addr)
	conn, err := fsx.Dial(&fsx.Remote{User: "u", Host: host, Port: port}, "pw", true, "")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, err = conn.ReadFile(filepath.ToSlash(t.TempDir()) + "/missing")
	if !isNoSuchFile(err) {
		t.Errorf("err = %v (%T), want no-such-file", err, err)
	}
}
