package git

import (
	"context"
	"strconv"
	"strings"
)

// CommitRow 是提交列表的一行。Refs 是分支/标签等引用（已去掉两侧括号）；
// Merge 报告是否为合并提交（多父）。
type CommitRow struct {
	Hash      string
	ShortHash string
	Author    string
	Date      string
	Refs      string
	Subject   string
	Merge     bool
}

// logSEP 是 pretty format 的字段分隔符（ASCII 单元分隔符，不会出现在单行消息里）。
const logSEP = "\x1f"

// LogCommits 返回当前分支（HEAD 可达）的提交（按时间倒序）：skip 跳过最前
// 的 N 条，limit 限制条数（<=0 不限制）。用于提交历史分页加载与搜索全量
// 快照；只看当前检出的分支（detached HEAD 则看 HEAD 的祖先链），不含其它
// 未合并分支的独有提交。
func LogCommits(repoPath string, skip, limit int) ([]CommitRow, error) {
	return LogCommitsContext(context.Background(), repoPath, skip, limit)
}

// LogCommitsContext 是 LogCommits 的可取消版本。
func LogCommitsContext(ctx context.Context, repoPath string, skip, limit int) ([]CommitRow, error) {
	args := []string{"log", "HEAD", "--date=short"}
	if skip > 0 {
		args = append(args, "--skip="+strconv.Itoa(skip))
	}
	if limit > 0 {
		args = append(args, "--max-count="+strconv.Itoa(limit))
	}
	args = append(args,
		"--pretty=format:%H"+logSEP+"%h"+logSEP+"%an"+logSEP+"%ad"+logSEP+"%d"+logSEP+"%s"+logSEP+"%P")
	out, err := RunContext(ctx, repoPath, args...)
	if err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		// 空仓库/尚未产生首个提交的 unborn 分支：HEAD 无提交，git log 非零
		// 退出；rev-parse --verify --quiet HEAD 以退出码 1 报告缺失（非 git
		// 目录/损坏仓库是 128 等其它码）。只有前者是空历史，返回 0 条让历史
		// 页展示「没有提交」，其余错误照常上抛。
		if commandExited(err) {
			if _, revErr := RunContext(ctx, repoPath, "rev-parse", "--verify", "--quiet", "HEAD"); revErr != nil {
				if code, ok := commandExitCode(revErr); ok && code == 1 {
					return nil, nil
				}
			}
		}
		return nil, err
	}
	var rows []CommitRow
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			continue
		}
		parts := strings.Split(line, logSEP)
		if len(parts) < 6 {
			continue
		}
		rows = append(rows, CommitRow{
			Hash:      parts[0],
			ShortHash: parts[1],
			Author:    parts[2],
			Date:      parts[3],
			Refs:      strings.TrimSuffix(strings.TrimPrefix(parts[4], " ("), ")"),
			Subject:   parts[5],
			// %P 父哈希以空格分隔：多于一个父即合并提交；旧格式无此字段按非合并处理
			Merge: len(parts) >= 7 && strings.Contains(strings.TrimSpace(parts[6]), " "),
		})
	}
	return rows, nil
}

// CommitPatch 返回单个提交的补丁（不带提交说明头）。
func CommitPatch(repoPath, hash string) (string, error) {
	return CommitPatchContext(context.Background(), repoPath, hash)
}

// CommitPatchContext 是 CommitPatch 的可取消版本。
func CommitPatchContext(ctx context.Context, repoPath, hash string) (string, error) {
	return RunContext(ctx, repoPath, "show", "--format=", "--patch", hash)
}

// IsMergeCommit 判断提交是否为合并提交：revert 需要 -m，第一版明确不支持。
func IsMergeCommit(repoPath, hash string) (bool, error) {
	out, err := Run(repoPath, "rev-list", "--parents", "-n", "1", hash)
	if err != nil {
		return false, err
	}
	return len(strings.Fields(strings.TrimSpace(out))) > 2, nil
}

// RevertCommit 生成反向提交撤销指定提交（--no-edit 不弹编辑器）。
func RevertCommit(repoPath, hash string) error {
	_, err := runWriteGit(repoPath, "revert", "--no-edit", hash)
	return err
}
