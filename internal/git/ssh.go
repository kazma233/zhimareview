package git

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"zhimareview/internal/fsx"
)

// 远程 git 路由：目录路径以 ssh:// 规格开头即走 SSH exec。porcelain
// 是纯文本协议，两端输出一致——解析层零改动，只有执行端分流。连接由
// 应用层注册进 fsx 的注册表（workspace 持有，关闭时注销）。

// ErrRemoteNotConnected 是远程路径没有可用连接的统一错误：errKind 按
// errors.Is 归为 not_connected（连接失活 ≠ 命令失败），不依赖错误文本。
var ErrRemoteNotConnected = errors.New("远程未连接")

// runRemote 经注册连接在远程执行 git 命令。错误口径与本地 Run 一致：
// 「git <前 3 段> — <stderr>」，非零退出/超时/取消都返回错误。ctx 取消
// （搜索改写查询）经 Output 关闭 session channel，不再等旧 exec 跑完。
func runRemote(ctx context.Context, r *fsx.Remote, dir string, args []string) (string, error) {
	conn := fsx.RemoteConn(r)
	if conn == nil {
		head := args
		if len(head) > 3 {
			head = head[:3]
		}
		return "", fmt.Errorf("git %s — %w", strings.Join(head, " "), ErrRemoteNotConnected)
	}
	// 本地 Run 的两个环境约束等价成 -c 传参：ssh exec 不经环境注入，
	// core.optionalLocks 是 GIT_OPTIONAL_LOCKS 的配置口径
	full := append([]string{"-c", "core.quotePath=false", "-c", "core.optionalLocks=false"}, args...)
	stdout, _, err := conn.Output(ctx, dir, []string{"GIT_TERMINAL_PROMPT=0"}, "git", full...)
	if err != nil {
		if code, ok := fsx.ExitStatus(err); ok {
			return "", &commandExitError{msg: err.Error(), code: code}
		}
		return "", err
	}
	return stdout, nil
}

// repoCandidate 是仓库发现的一个候选：模型路径（本地绝对路径或远程
// 规格）与相对根的路径。本地 BFS 与远程 find 两条发现路径共用。
type repoCandidate struct {
	path string
	rel  string
}

// remoteRepoPath 拼远程仓库规格：rel 为空（根仓库）直接用根规格——
// 拼斜杠会出现 ssh://u@h// 的尾斜杠，下游 abs 拼接成 //file 双斜杠
// （本地 Repo.Path 无尾斜杠，两端同一语义）。
func remoteRepoPath(spec, rel string) string {
	if rel == "" {
		return spec
	}
	return spec + "/" + rel
}

// findReposRemoteCheckedContext 用一条 find 命令镜像本地 BFS 的可达性口径：点目录
// 与依赖目录整枝剪掉（find 不下探被剪目录，与本地「点目录不下探」同义），
// 输出的 .git 条目（目录与 worktree 指针文件都是）反推候选，再经
// rev-parse 并发校验。一条命令换回整棵树，远程逐目录 RTT 不可承受。
// find 执行失败（连接失活/命令不可用）上抛，不与「无仓库」混同。
func findReposRemoteCheckedContext(ctx context.Context, r *fsx.Remote, root string) ([]Repo, error) {
	conn := fsx.RemoteConn(r)
	if conn == nil {
		return nil, ErrRemoteNotConnected
	}
	// 候选校验与仓库路径都走规格前缀（isWorkTreeRootContext 经 RunContext 路由远程）
	spec := r.EncodeRoot(root)
	out, _, err := conn.Output(ctx, root, []string{"LC_ALL=C"}, "find", findPruneArgs()...)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	candidates := parseFindCandidates(out)

	// 并发校验（8）：空/损坏 .git 会被 git 忽略，仅凭名字登记会让父仓库
	// 的同一批改动按子仓库再报一遍——与本地同口径
	valid := make([]bool, len(candidates))
	for k, ok := range mapLimitContext(ctx, candidates, 8, func(rel string) bool {
		return isWorkTreeRootContext(ctx, remoteRepoPath(spec, rel))
	}) {
		valid[k] = ok
	}
	var validRels []string
	for k, rel := range candidates {
		if valid[k] {
			validRels = append(validRels, rel)
		}
	}
	kept := keepTopRels(validRels)
	var repos []Repo
	for _, rel := range kept {
		path := remoteRepoPath(spec, rel)
		repos = append(repos, Repo{Path: path, Name: repoName(repoCandidate{path: path, rel: rel}), Rel: rel})
	}
	sort.Slice(repos, func(i, j int) bool { return repos[i].Rel < repos[j].Rel })
	return repos, nil
}

// findPruneArgs 构造 find 的参数（不含命令名）：mindepth 1 让根目录不被
// 点名剪掉（点目录/依赖目录整枝不下探，与本地 BFS 的 SkipDir 口径同一份）。
func findPruneArgs() []string {
	args := []string{".", "-mindepth", "1", "(", "-name", ".*"}
	for name := range skipDirs {
		args = append(args, "-o", "-name", name)
	}
	return append(args, ")", "-prune", "-print")
}

// parseFindCandidates 把 find 输出解析成候选仓库的相对路径：每个 .git
// 条目（目录或 worktree 指针文件）指向其父目录；"./.git" 即根仓库（rel
// 为空）。
func parseFindCandidates(out string) []string {
	seen := map[string]bool{}
	var rels []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSuffix(line, "\r")
		line = strings.TrimPrefix(line, "./")
		if line == "" {
			continue
		}
		rel := ""
		if line != ".git" {
			if !strings.HasSuffix(line, "/.git") {
				continue
			}
			rel = strings.TrimSuffix(line, "/.git")
		}
		if !seen[rel] {
			seen[rel] = true
			rels = append(rels, rel)
		}
	}
	return rels
}

// keepTopRels 按就近有效仓库祖先过滤：祖先是非根仓库的候选不再登记
// （本地 BFS 下探时仓库内部不再走）；根仓库（rel 为空）不挡后代。
// 输入须按路径排序（父先于子）。
func keepTopRels(validRels []string) []string {
	var kept []string
	for _, rel := range validRels {
		blocked := false
		for _, a := range kept {
			if a != "" && strings.HasPrefix(rel, a+"/") {
				blocked = true
				break
			}
		}
		if !blocked {
			kept = append(kept, rel)
		}
	}
	return kept
}
