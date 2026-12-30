package git

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"zhimareview/internal/sshtest"
)

// 只读 git 包装函数的 ctx 取消必须传到 RunContext（本地 exec.CommandContext /
// 远程 conn.Output），返回可 errors.Is(context.Canceled) 识别的错误——尤其
// ShowObject 不能把取消当成「对象不存在」返回 (nil, false)。
func TestReadCommandsContextCancellation(t *testing.T) {
	repo := filepath.ToSlash(t.TempDir())
	initRepo(t, repo)
	write(t, repo+"/base.txt", "changed\n")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := LogCommitsContext(ctx, repo, 0, 10); !errors.Is(err, context.Canceled) {
		t.Errorf("LogCommitsContext err = %v, want context.Canceled", err)
	}
	if _, err := CommitPatchContext(ctx, repo, "HEAD"); !errors.Is(err, context.Canceled) {
		t.Errorf("CommitPatchContext err = %v, want context.Canceled", err)
	}
	if _, found, err := ShowObjectContext(ctx, repo, "HEAD", "base.txt"); found || !errors.Is(err, context.Canceled) {
		t.Errorf("ShowObjectContext = (_, %v, %v), want found=false and context.Canceled", found, err)
	}
	if _, err := IsBinaryDiffContext(ctx, repo, "base.txt", false); !errors.Is(err, context.Canceled) {
		t.Errorf("IsBinaryDiffContext err = %v, want context.Canceled", err)
	}
	if _, _, err := ReadWorktreeFileContext(ctx, repo, "base.txt"); !errors.Is(err, context.Canceled) {
		t.Errorf("ReadWorktreeFileContext err = %v, want context.Canceled", err)
	}
	if _, err := ReadStatusContext(ctx, repo); !errors.Is(err, context.Canceled) {
		t.Errorf("ReadStatusContext err = %v, want context.Canceled", err)
	}
	if _, err := ReadBranchStatusContext(ctx, repo); !errors.Is(err, context.Canceled) {
		t.Errorf("ReadBranchStatusContext err = %v, want context.Canceled", err)
	}
	if _, err := FindReposCheckedContext(ctx, repo); !errors.Is(err, context.Canceled) {
		t.Errorf("FindReposCheckedContext err = %v, want context.Canceled", err)
	}

	// 批量接口在取消后也不得返回「status=nil 且无错误」的半成品行。
	res := CollectChangesCheckedContext(ctx, []Repo{{Path: repo, Name: "r"}})
	if len(res.Changes) != 0 || len(res.Failed) != 1 {
		t.Errorf("CollectChangesCheckedContext = %+v, want no changes and 1 failed entry", res)
	}
	sts := ReadBranchStatusesCheckedContext(ctx, []Repo{{Path: repo, Name: "r"}})
	if err := sts[repo].Err; !errors.Is(err, context.Canceled) {
		t.Errorf("ReadBranchStatusesCheckedContext err = %v, want context.Canceled", err)
	}
}

// mapLimitContext：前 limit 个任务在途时取消 ctx，排队任务一个都不启动 fn。
func TestMapLimitContextDropsQueuedAfterCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	var calls atomic.Int32

	items := make([]int, 12)
	for i := range items {
		items[i] = i
	}
	done := make(chan struct{})
	go func() {
		mapLimitContext(ctx, items, 2, func(i int) int {
			if calls.Add(1) <= 2 {
				started <- struct{}{}
				<-release
			}
			return i
		})
		close(done)
	}()

	<-started
	<-started
	cancel()
	close(release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("mapLimitContext did not return after cancel and release")
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("fn invoked %d times, want only the 2 in-flight workers", got)
	}
}

// 远程 LogCommits 在慢 git log 在途时取消 ctx：经 runRemote → conn.Output 关闭
// session，返回 context.Canceled 而不是等满钩子延时。
func TestLogCommitsContextRemoteCancel(t *testing.T) {
	spec, sandbox := remoteGitEnv(t)
	repo := filepath.Join(sandbox, "repo")
	gitInitAt(t, repo)

	restore := sshtest.SetSlowExec("--date=short", 2*time.Second)
	defer restore()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	timer := time.AfterFunc(80*time.Millisecond, cancel)
	defer timer.Stop()

	start := time.Now()
	_, err := LogCommitsContext(ctx, spec("/repo"), 0, 10)
	elapsed := time.Since(start)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("LogCommitsContext err = %v, want context.Canceled", err)
	}
	if elapsed >= 1500*time.Millisecond {
		t.Fatalf("LogCommitsContext returned after %v, want prompt cancel", elapsed)
	}
}

// 取消/超时错误在带 stderr 正文时保留 stderr 以便诊断，同时仍可用 errors.Is 识别 context.Canceled。
func TestCancelledGitErrorKeepsStderr(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := cancelledGitError(ctx, []string{"pull", "origin", "main", "--ff-only"}, "error: cannot pull with rebase: local changes")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want errors.Is(context.Canceled)", err)
	}
	if !strings.Contains(err.Error(), "cannot pull with rebase") {
		t.Fatalf("err = %q, lost stderr text", err.Error())
	}
}
