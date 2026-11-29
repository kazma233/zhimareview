package git

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// status 的机会式 index 刷新必须被禁用（GIT_OPTIONAL_LOCKS=0）：只读采集
// 不写 .git/index.lock。这份写入既会与外部 git 撞锁，又会被文件监听当成
// 事件触发下一轮采集——「采集 → 写 index → 提示 → 再采集」自激励回环的
// 燃料（决策坑 6 修订）。
func TestReadStatusDoesNotRefreshIndex(t *testing.T) {
	dir := filepath.ToSlash(t.TempDir())
	initRepo(t, dir)
	index := dir + "/.git/index"

	// 阴性对照：先把 tracked 文件 mtime 拨旧使 index 失新，普通 git status
	// 会借机重写 index——证明夹具的「失新」在本机真实触发刷新
	stale := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(dir+"/base.txt", stale, stale); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "status", "--porcelain")
	refreshed, err := os.Stat(index)
	if err != nil {
		t.Fatal(err)
	}

	// 再次失新后走应用的采集路径：index 必须原样（未被刷新重写）
	stale = time.Now().Add(-3 * time.Hour)
	if err := os.Chtimes(dir+"/base.txt", stale, stale); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadStatus(dir); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(index)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(refreshed.ModTime()) {
		t.Fatalf("status refreshed the index: %v -> %v", refreshed.ModTime(), after.ModTime())
	}
}
