package git

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"zhimareview/internal/fsx"
)

// Repo 是仓库发现结果。
type Repo struct {
	// Path 仓库绝对路径（`/` 分隔）
	Path string
	// Name 目录名
	Name string
	// Rel 相对根目录的路径；根仓库为空
	Rel string
}

// skipDirs 只跳过依赖/构建产物目录：它们不会放业务仓库，递归进去只会拖慢扫描。
var skipDirs = map[string]bool{
	"node_modules": true, "target": true, "dist": true,
	"build": true, "vendor": true, "venv": true,
	"__pycache__": true,
}

// SkipDir 是「目录要不要下探/监听」的唯一口径：点开头的隐藏目录
// （.idea/.svn/.gradle/.git 等）加上依赖/构建产物。仓库扫描与文件监听
// 必须共用同一份规则，否则监听侧会为扫描侧认定无业务仓库的目录
// （如 .idea）持续触发重采集。
func SkipDir(name string) bool {
	return strings.HasPrefix(name, ".") || skipDirs[name]
}

// FindRepos 从根目录向下广度优先扫描 git 仓库。
// 每层目录并发读取；找到仓库后不再往里深入（其中的嵌套仓库随子仓库一起管理），
// 根仓库本身继续扫描子目录。单个目录读取失败按空目录处理。
func FindRepos(root string) []Repo {
	repos, _ := FindReposChecked(root)
	return repos
}

// FindReposChecked 同 FindRepos，并把「整轮发现失败」上抛：远程根的 find
// 失败（连接失活）与「根下没有仓库」是两个事实，调用方据此区分「清空模型」
// 与「保留上一版」。本地逐目录吞错的既有口径不变（单目录失败按空目录）。
func FindReposChecked(root string) ([]Repo, error) {
	return FindReposCheckedContext(context.Background(), root)
}

// FindReposCheckedContext 是 FindReposChecked 的可取消版本：取消即中止 BFS 与
// 在途 rev-parse 校验。
func FindReposCheckedContext(ctx context.Context, root string) ([]Repo, error) {
	root = filepath.ToSlash(root)
	if r, pure, perr := fsx.ParseRoot(root); perr == nil && r != nil {
		return findReposRemoteCheckedContext(ctx, r, pure)
	}
	var repos []Repo
	frontier := []repoCandidate{{path: root, rel: ""}}
	for len(frontier) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// 每层并发读目录（上限 16），分层扫描
		entriesPer := mapLimitContext(ctx, frontier, 16, func(it repoCandidate) []os.DirEntry {
			entries, err := os.ReadDir(it.path)
			if err != nil {
				return nil
			}
			return entries
		})
		// 有 .git 只是「可能」是仓库：空/损坏的 .git 目录会被 git 忽略、
		// 向上解析到父仓库，仅凭名字登记会让父仓库的同一批改动按子仓库再报一遍。
		// 交 git 自己判定（并发上限 8），无效条目按普通目录继续下探。
		var candidates []int
		for i, entries := range entriesPer {
			for _, e := range entries {
				if e.Name() == ".git" {
					candidates = append(candidates, i)
					break
				}
			}
		}
		isRepo := make([]bool, len(frontier))
		for k, ok := range mapLimitContext(ctx, candidates, 8, func(i int) bool {
			return isWorkTreeRootContext(ctx, frontier[i].path)
		}) {
			isRepo[candidates[k]] = ok
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		next := make([]repoCandidate, 0, len(frontier))
		for i, it := range frontier {
			entries := entriesPer[i]
			if isRepo[i] {
				repos = append(repos, Repo{
					Path: it.path,
					Name: repoName(it),
					Rel:  it.rel,
				})
				if it.rel != "" {
					continue
				}
			}
			for _, e := range entries {
				// 点开头目录（.idea/.svn/.gradle 等）不下探：不会放业务仓库，
				// 只会拖慢扫描（.git 在上面 hasGit 检查里消费，不受影响）
				if !e.IsDir() || SkipDir(e.Name()) {
					continue
				}
				childRel := e.Name()
				if it.rel != "" {
					childRel = it.rel + "/" + e.Name()
				}
				next = append(next, repoCandidate{path: it.path + "/" + e.Name(), rel: childRel})
			}
		}
		frontier = next
	}
	sort.Slice(repos, func(i, j int) bool { return repos[i].Rel < repos[j].Rel })
	return repos, nil
}

// isWorkTreeRootContext 让 git 判定目录是不是工作树根：`--show-prefix` 为空表示
// 当前目录就是工作树根，普通 .git 目录与 worktree/子模块的 .git 指针走同一
// 判定；报错或前缀非空（目录其实位于上层仓库内部）都不算仓库。
func isWorkTreeRootContext(ctx context.Context, dir string) bool {
	prefix, err := RunContext(ctx, dir, "rev-parse", "--show-prefix")
	if err != nil {
		return false
	}
	return strings.TrimSpace(prefix) == ""
}

// repoName 取目录名；根仓库（rel 为空）取路径末段，取不到（如盘根）退回完整路径
func repoName(it repoCandidate) string {
	if it.rel != "" {
		parts := strings.Split(it.rel, "/")
		return parts[len(parts)-1]
	}
	parts := strings.Split(it.path, "/")
	for i := len(parts) - 1; i >= 0; i-- {
		if parts[i] != "" {
			return parts[i]
		}
	}
	return it.path
}

// mapLimit 受限并发映射：结果按输入顺序排列。
func mapLimit[T, R any](items []T, limit int, fn func(T) R) []R {
	return mapLimitContext(context.Background(), items, limit, fn)
}

// mapLimitContext 同 mapLimit，但 ctx 取消后还没拿到并发槽的任务直接放弃，
// 不再启动排队中的 git 子进程；已放弃的位置保留零值。
func mapLimitContext[T, R any](ctx context.Context, items []T, limit int, fn func(T) R) []R {
	results := make([]R, len(items))
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for i, it := range items {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			if ctx.Err() != nil {
				return
			}
			results[i] = fn(it)
		}()
	}
	wg.Wait()
	return results
}
