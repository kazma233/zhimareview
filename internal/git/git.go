// Package git 封装系统 git CLI：仓库发现、状态采集、对象读取与暂存/提交。
// 行为契约：porcelain v1、
// staged/unstaged/untracked 三区、应用内路径统一 `/` 分隔；改名/复制条目
// Path 一律取新路径（文件现所在），旧路径携带在 OrigPath。
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"zhimareview/internal/fsx"
)

const gitTimeout = 2 * time.Minute

// gitPath 解析真实 git 可执行文件。scoop 等包管理器的 shim 在 GUI 应用
// （无控制台）下启动真 git 会报 ERROR_NO_DATA 并弹黑框——读 shim 同目录的
// .shim 文本拿真实路径绕过；找不到就退回 PATH 查找结果。
var gitPath = sync.OnceValue(func() string {
	p, err := exec.LookPath("git")
	if err != nil {
		return "git"
	}
	shim := strings.TrimSuffix(p, ".exe") + ".shim"
	if data, err := os.ReadFile(shim); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if path, ok := strings.CutPrefix(line, "path = "); ok {
				return strings.Trim(strings.TrimSpace(path), `"`)
			}
			if path, ok := strings.CutPrefix(line, "path="); ok {
				return strings.Trim(strings.TrimSpace(path), `"`)
			}
		}
	}
	return p
})

// Run 执行 git 命令返回 stdout；非零退出与超时都返回错误，错误信息带 stderr 前 3 个参数。
// core.quotePath=false 让非 ASCII 路径按 UTF-8 原样返回，不转八进制转义。
// 目录以 ssh:// 规格开头即路由远程 exec（连接经 fsx 注册表查找）。
func Run(dir string, args ...string) (string, error) {
	return RunContext(context.Background(), dir, args...)
}

// RunContext 是 Run 的可取消版本：搜索等可被新输入取代的后台读用它，
// 用户改写查询时直接终止旧 git 进程，而不是等它扫完再丢弃结果。
// 远程路径的取消经 runRemote 关闭 ssh session channel：客户端立即放弃
// 等待，真实 sshd 会随之终止远端子进程。
func RunContext(ctx context.Context, dir string, args ...string) (string, error) {
	if r, pure, perr := fsx.ParseRoot(dir); perr == nil && r != nil {
		out, err := runRemote(ctx, r, pure, args)
		if err != nil && ctx.Err() != nil {
			return "", cancelledGitError(ctx, args, "")
		}
		return out, err
	}
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, gitPath(), append([]string{"-c", "core.quotePath=false"}, args...)...)
	cmd.Dir = dir
	// GUI 没有可交互终端：禁止 git 等待终端输入（凭据提示会一直挂到超时）；
	// 已配置的 credential helper 不受影响。GIT_OPTIONAL_LOCKS=0 禁掉读命令的
	// 机会式 index 刷新（status 不再写 .git/index.lock）：这份写入既会与外部
	// git 撞锁，又会被文件监听当成事件触发下一轮采集，形成
	// 「采集 → 写 index → 提示 → 再采集」的自激励回环（决策坑 6）。
	// add/commit 等必需写不受影响。
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	hideConsole(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return stdout.String(), nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) || ctx.Err() != nil {
		head := args
		if len(head) > 3 {
			head = head[:3]
		}
		reason := strings.TrimSpace(stderr.String())
		if reason == "" {
			// 普通非零退出时 ctx 尚未超时（Err 为 nil），回退到原始错误
			if ctxErr := ctx.Err(); ctxErr != nil {
				reason = ctxErr.Error()
			} else {
				reason = err.Error()
			}
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", cancelledGitError(ctx, args, strings.TrimSpace(stderr.String()))
		}
		msg := fmt.Sprintf("git %s — %s", strings.Join(head, " "), reason)
		// 只有 git 真正跑完并给出非零退出码才是「命令结论」；超时被杀的
		// 子进程或启动失败属于执行失败，上层不能当「对象不存在」。
		if errors.As(err, &exitErr) && ctx.Err() == nil {
			return "", &commandExitError{msg: msg, code: exitErr.ExitCode()}
		}
		return "", errors.New(msg)
	}
	return "", err
}

// cancelledGitError 把取消/超时包装为保留 ctx.Err() 可 errors.Is 识别的错误，
// 同时附上已有 stderr 便于诊断（内部超时时 git 往往已输出错误正文）：
// 上层据此区分「被取代而取消」与「git 命令真的失败」。
func cancelledGitError(ctx context.Context, args []string, stderrText string) error {
	head := args
	if len(head) > 3 {
		head = head[:3]
	}
	if stderrText != "" {
		return fmt.Errorf("git %s — %s: %w", strings.Join(head, " "), stderrText, ctx.Err())
	}
	return fmt.Errorf("git %s — %w", strings.Join(head, " "), ctx.Err())
}

// commandExitError 表示 git 命令已实际执行并以非零状态退出；连接/启动/
// 超时等执行失败不属于此类型。
type commandExitError struct {
	msg  string
	code int
}

func (e *commandExitError) Error() string { return e.msg }

// ExitCode 与 *exec.ExitError 同名，供 commandExited 统一识别本地与远程。
func (e *commandExitError) ExitCode() int { return e.code }

// commandExitCode 返回 git 命令非零退出的退出码（本地包装与远程
// ExitStatus 共用 ExitCode 方法）；连接/启动/超时等执行失败返回 false。
func commandExitCode(err error) (int, bool) {
	var ec interface{ ExitCode() int }
	if !errors.As(err, &ec) {
		return 0, false
	}
	return ec.ExitCode(), true
}

// commandExited 报告 err 是否是 git 命令以非零退出码结束（而不是连接/
// 执行失败）。
func commandExited(err error) bool {
	_, ok := commandExitCode(err)
	return ok
}

// ShowObject 读取 git 对象内容（rev 如 HEAD、:0=index）。
// 对象在该 rev 不存在时 found=false；读取失败的其它错误原样返回。
func ShowObject(repoPath, rev, path string) (string, bool, error) {
	return ShowObjectContext(context.Background(), repoPath, rev, path)
}

// ShowObjectContext 是 ShowObject 的可取消版本；取消时返回错误而非 found=false，
// 避免把被取代的旧加载误读成「对象不存在」。
func ShowObjectContext(ctx context.Context, repoPath, rev, path string) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, cancelledGitError(ctx, []string{"cat-file", "-e"}, "")
	}
	// cat-file -e 静默探测存在性：非零退出即对象不存在，避免解析 show 的错误文本。
	// 但连接/执行失败（不是命令退出）必须传上去——上层不能用空旧侧冒充新增文件。
	if _, err := RunContext(ctx, repoPath, "cat-file", "-e", rev+":"+path); err != nil {
		if ctx.Err() != nil {
			return "", false, cancelledGitError(ctx, []string{"cat-file", "-e"}, "")
		}
		if !commandExited(err) {
			return "", false, err
		}
		return "", false, nil
	}
	out, err := RunContext(ctx, repoPath, "show", rev+":"+path)
	if err != nil {
		return "", false, err
	}
	return out, true, nil
}

// IsBinaryDiffContext 探测文件的 diff 是否为二进制：numstat 的增删列是 "-"。
func IsBinaryDiffContext(ctx context.Context, repoPath, path string, staged bool) (bool, error) {
	args := []string{"diff", "--numstat", "--", path}
	if staged {
		args = []string{"diff", "--cached", "--numstat", "--", path}
	}
	out, err := RunContext(ctx, repoPath, args...)
	if err != nil {
		return false, err
	}
	lines := strings.Split(out, "\n")
	return len(lines) > 0 && strings.HasPrefix(lines[0], "-\t"), nil
}

// ReadWorktreeFile 读工作区文件；不存在（已删除）时 found=false。
// ssh:// 规格路径走远程 SFTP 读（NoSuchFile 等价「已删除」）。
func ReadWorktreeFile(repoPath, path string) (string, bool, error) {
	return ReadWorktreeFileContext(context.Background(), repoPath, path)
}

// ReadWorktreeFileContext 是 ReadWorktreeFile 的可取消版本：SFTP/本地读取接口本身
// 不带 ctx，前后检查 ctx 以跳过已取消批次中的多余网络往返。
func ReadWorktreeFileContext(ctx context.Context, repoPath, path string) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	if r, dir, perr := fsx.ParseRoot(repoPath); perr == nil && r != nil {
		conn := fsx.RemoteConn(r)
		if conn == nil {
			return "", false, fmt.Errorf("read worktree file — %w", ErrRemoteNotConnected)
		}
		data, err := conn.ReadFile(dir + "/" + path)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", false, ctxErr
		}
		if err != nil {
			if isNoSuchFile(err) {
				return "", false, nil
			}
			return "", false, err
		}
		return string(data), true, nil
	}
	data, err := os.ReadFile(repoPath + "/" + path)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", false, ctxErr
	}
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, err
	}
	return string(data), true, nil
}

// WriteWorktreeFile 写工作区文件（逐 hunk 还原的落盘通道）。
func WriteWorktreeFile(repoPath, path, content string) error {
	if r, dir, perr := fsx.ParseRoot(repoPath); perr == nil && r != nil {
		conn := fsx.RemoteConn(r)
		if conn == nil {
			return fmt.Errorf("write worktree file — %w", ErrRemoteNotConnected)
		}
		return conn.WriteFile(dir+"/"+path, []byte(content))
	}
	return os.WriteFile(repoPath+"/"+path, []byte(content), 0o644)
}

// RemoveWorktreeFile 删工作区文件（还原未跟踪文件即删除）；不存在视为已删。
func RemoveWorktreeFile(repoPath, path string) error {
	if r, dir, perr := fsx.ParseRoot(repoPath); perr == nil && r != nil {
		conn := fsx.RemoteConn(r)
		if conn == nil {
			return fmt.Errorf("remove worktree file — %w", ErrRemoteNotConnected)
		}
		return conn.Remove(dir + "/" + path)
	}
	err := os.Remove(repoPath + "/" + path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// isNoSuchFile 判定 SFTP 的「文件不存在」：pkg/sftp 会把 NoSuchFile
// 规范化成 os.ErrNotExist，与本地 os.ReadFile 的 NotExist 同口径。
func isNoSuchFile(err error) bool {
	return errors.Is(err, os.ErrNotExist)
}

// writeMu 序列化本进程内的 git 写操作：index 是仓库级全局资源，
// 并发 add/reset/commit/revert 会互踩 index.lock——尤其 watcher 触发的
// status（opportunistic 更新 index）与用户点击的暂存并发时。
var writeMu sync.Mutex

// runWriteGit 执行写命令：写互斥 + index.lock 撞锁退避重试。
// 撞锁时写操作未生效（ref 更新在 index 写之后），重放是安全的。
func runWriteGit(dir string, args ...string) (string, error) {
	writeMu.Lock()
	defer writeMu.Unlock()
	for attempt := 0; ; attempt++ {
		out, err := Run(dir, args...)
		if err == nil || attempt >= 2 || !strings.Contains(err.Error(), "index.lock") {
			return out, err
		}
		// 外部 git 进程持锁：退避后重试
		time.Sleep(time.Duration(200*(attempt+1)) * time.Millisecond)
	}
}

// StageFiles 文件级暂存。
func StageFiles(repoPath string, paths []string) error {
	_, err := runWriteGit(repoPath, append([]string{"add", "--"}, paths...)...)
	return err
}

// UnstageFiles 取消暂存（index 回到 HEAD，工作区不动）。
func UnstageFiles(repoPath string, paths []string) error {
	_, err := runWriteGit(repoPath, append([]string{"reset", "--"}, paths...)...)
	return err
}

// RestoreFiles 把文件在 index 与工作区都还原到 HEAD（整文件回滚）：
// 一条 restore 同时覆盖已暂存与未暂存改动，改名要把新旧路径一起传入。
// 新增文件在 HEAD 没有对象时由 restore 从 index 移除并删除工作区副本。
func RestoreFiles(repoPath string, paths []string) error {
	_, err := runWriteGit(repoPath, append([]string{"restore", "--source=HEAD", "--staged", "--worktree", "--"}, paths...)...)
	return err
}

// RemoveAddedFile 删除已加入 index 的新增文件（index 与工作区一起）。
// HEAD 尚未建立（unborn）时 RestoreFiles 没有来源可依，整文件回滚走 rm。
func RemoveAddedFile(repoPath, path string) error {
	_, err := runWriteGit(repoPath, "rm", "-f", "--", path)
	return err
}

// CommitRepo 提交暂存区；无内容或身份未配置时 git 非零退出，由调用方展示。
func CommitRepo(repoPath, message string) error {
	_, err := runWriteGit(repoPath, "commit", "-m", message)
	return err
}
