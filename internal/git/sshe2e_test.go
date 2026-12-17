package git

import (
	"os"
	"strings"
	"testing"

	"zhimareview/internal/fsx"
)

// 真实 sshd（WSL ssh_e2e_server）上的远程 git 端到端：发现、porcelain、
// 历史、还原写回。环境变量门控，配置见 docs/runbooks/ssh-e2e-server.md。
// 布局约定（服务端 /home/tester/e2e-root）：
//
//	e2e-root/proj         仓库（README.md 有未暂存修改、src/main.go 已提交）
//	e2e-root/proj/nested  嵌套仓库（非根仓库祖先 → 不登记）
//	e2e-root/proj/vendor/lib/.git  假仓库（vendor 剪枝 → 不发现）
//
//	ZHIMA_SSH_E2E_ROOT  /home/tester/e2e-root
//	ZHIMA_SSH_E2E_PROJ  /home/tester/e2e-root/proj

func e2eSpec(t *testing.T, env, suffix string) string {
	t.Helper()
	v := strings.TrimSuffix(strings.TrimSpace(os.Getenv(env)), "/")
	if v == "" {
		t.Skipf("%s not set", env)
	}
	return v + suffix
}

// e2eAddrEnv 是 git E2E 的连接参数包。
type e2eAddrEnv struct {
	addr, user, password string
}

func e2eGitCfg(t *testing.T) e2eAddrEnv {
	t.Helper()
	c := e2eAddrEnv{
		addr:     os.Getenv("ZHIMA_SSH_E2E_ADDR"),
		user:     os.Getenv("ZHIMA_SSH_E2E_USER"),
		password: os.Getenv("ZHIMA_SSH_E2E_PASSWORD"),
	}
	if c.addr == "" || c.user == "" || c.password == "" {
		t.Skip("ZHIMA_SSH_E2E_* not set")
	}
	return c
}

// e2eGitEnv 建连接并注册（git 层路由需要）；随测试注销并关闭。
func e2eGitEnv(t *testing.T) {
	t.Helper()
	c := e2eGitCfg(t)
	host, port, ok := e2eSplitAddr(c.addr)
	if !ok {
		t.Fatalf("bad addr %q", c.addr)
	}
	conn, err := fsx.Dial(&fsx.Remote{User: c.user, Host: host, Port: port}, c.password, false, os.Getenv("ZHIMA_SSH_E2E_KNOWNHOSTS"))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	fsx.RegisterRemote(conn)
	t.Cleanup(func() {
		fsx.UnregisterRemote(conn)
		conn.Close()
	})
}

// e2eSplitAddr 拆 "host:port"。
func e2eSplitAddr(addr string) (string, int, bool) {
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

// e2eRemote 把环境拼成连接规格（user 来自环境，与注册连接一致）。
func e2eRemote(t *testing.T, suffix string) string {
	t.Helper()
	user := strings.TrimSpace(os.Getenv("ZHIMA_SSH_E2E_USER"))
	return "ssh://" + user + "@" + strings.TrimSpace(os.Getenv("ZHIMA_SSH_E2E_ADDR")) + suffix
}

// 发现：根下唯一登记 proj；嵌套仓库与非业务目录里的假仓库不出现。
func TestE2ERemoteGitDiscovery(t *testing.T) {
	e2eGitEnv(t)
	root := e2eSpec(t, "ZHIMA_SSH_E2E_ROOT", "")
	repos := FindRepos(e2eRemote(t, root))
	if len(repos) != 1 {
		t.Fatalf("repos = %+v, want exactly proj", repos)
	}
	if repos[0].Rel != "proj" || repos[0].Name != "proj" {
		t.Errorf("repo = %+v, want rel/name proj", repos[0])
	}
	if !strings.HasSuffix(repos[0].Path, "/e2e-root/proj") {
		t.Errorf("path = %q, want spec-prefixed proj", repos[0].Path)
	}
}

// porcelain 与本地口径一致：分支、未暂存改动可读。
func TestE2ERemoteGitStatus(t *testing.T) {
	e2eGitEnv(t)
	proj := e2eSpec(t, "ZHIMA_SSH_E2E_PROJ", "")
	st, err := ReadStatus(e2eRemote(t, proj))
	if err != nil {
		t.Fatal(err)
	}
	if st.Branch != "main" {
		t.Errorf("branch = %q, want main", st.Branch)
	}
	found := false
	for _, f := range st.Unstaged {
		if f.Path == "README.md" {
			found = true
		}
	}
	if !found {
		t.Errorf("unstaged = %+v, want README.md", st.Unstaged)
	}
}

// 还原写回：远程 RestoreFiles（git checkout --）后工作区回到 HEAD 内容。
func TestE2ERemoteGitRestore(t *testing.T) {
	e2eGitEnv(t)
	proj := e2eSpec(t, "ZHIMA_SSH_E2E_PROJ", "")
	spec := e2eRemote(t, proj)

	if err := RestoreFiles(spec, []string{"README.md"}); err != nil {
		t.Fatal(err)
	}
	data, ok, err := ReadWorktreeFile(spec, "README.md")
	if err != nil || !ok {
		t.Fatalf("read after restore: %q %v %v", data, ok, err)
	}
	if strings.Contains(string(data), "modified") {
		t.Errorf("README restored = %q, want HEAD content", data)
	}
	// 测试可重复：还原后补回修改
	if err := WriteWorktreeFile(spec, "README.md", "base\nmodified\n"); err != nil {
		t.Fatal(err)
	}
}

// 提交历史经远程 exec 可读。
func TestE2ERemoteGitHistory(t *testing.T) {
	e2eGitEnv(t)
	proj := e2eSpec(t, "ZHIMA_SSH_E2E_PROJ", "")
	rows, err := LogCommits(e2eRemote(t, proj), 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	var hasInit bool
	for _, r := range rows {
		if strings.Contains(r.Subject, "init") {
			hasInit = true
		}
	}
	if !hasInit {
		t.Errorf("history = %+v, want init commit", rows)
	}
}

// 工作区文件经 SFTP 读回（diff 工作区侧的通道）。
func TestE2ERemoteGitWorktreeRead(t *testing.T) {
	e2eGitEnv(t)
	proj := e2eSpec(t, "ZHIMA_SSH_E2E_PROJ", "")
	data, ok, err := ReadWorktreeFile(e2eRemote(t, proj), "README.md")
	if err != nil || !ok {
		t.Fatalf("read: %q %v %v", data, ok, err)
	}
	if !strings.HasPrefix(string(data), "base") {
		t.Errorf("README = %q, want base-prefixed content", data)
	}
}
