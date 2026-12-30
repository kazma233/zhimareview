package git

import (
	"context"
	"strconv"
	"strings"
)

// StatusFile 是 porcelain v1 的一行：X 是 staged 位，Y 是 unstaged 位。
type StatusFile struct {
	X, Y byte
	// Path 一律是文件现所在的新路径；改名/复制行（R/C，形如 "old -> new"）
	// 的旧路径单独记在 OrigPath。打开、分组、暂存等落盘操作都按新路径走。
	Path      string
	OrigPath  string
	Untracked bool
}

// RepoStatus 是一次 git status 的三区分类结果。
type RepoStatus struct {
	Branch    string
	Staged    []StatusFile
	Unstaged  []StatusFile
	Untracked []StatusFile
}

// Change 是压平到侧栏的一个改动文件。
// Section 取值 unstaged / staged / untracked；Code 是对应的 porcelain 状态位。
// OrigPath 是改名/复制条目的旧路径（diff 旧侧、展示用），非改名为空。
// Added/Deleted 是该改动在所属分区的行数统计（unstaged 对 index、staged 对
// HEAD 的 diff --numstat；untracked 文本文件按内容行数计新增），二进制与
// 读取失败计 0。
type Change struct {
	RepoPath string
	RepoRel  string
	Path     string
	OrigPath string
	Section  string
	Code     string
	Added    int
	Deleted  int
}

// ReadStatus 读取一个仓库的分支名与三区改动。
// -uall 让未跟踪目录展开成逐个文件；唯一下探不了的例外是嵌套仓库
// （.git 子目录），porcelain 固定输出 "dir/"——尾斜杠在解析处归一，
// 否则侧栏按 "/" 切路径得到空名行，条目也无法当普通路径打开。
func ReadStatus(repoPath string) (*RepoStatus, error) {
	return ReadStatusContext(context.Background(), repoPath)
}

// ReadStatusContext 是 ReadStatus 的可取消版本。
func ReadStatusContext(ctx context.Context, repoPath string) (*RepoStatus, error) {
	out, err := RunContext(ctx, repoPath, "status", "--porcelain=v1", "--branch", "-uall")
	if err != nil {
		return nil, err
	}
	st := &RepoStatus{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "## ") {
			rest := line[3:]
			// "main...origin/main [ahead 1]" 只取本地段；detached 是 "HEAD (no branch)"
			if i := strings.Index(rest, "..."); i >= 0 {
				rest = rest[:i]
			}
			if i := strings.IndexByte(rest, ' '); i >= 0 {
				rest = rest[:i]
			}
			st.Branch = rest
			continue
		}
		if len(line) < 4 {
			continue
		}
		x, y := line[0], line[1]
		f := StatusFile{X: x, Y: y, Path: strings.TrimSuffix(line[3:], "/"), Untracked: x == '?' && y == '?'}
		// 改名/复制一行描述两个路径：Path 取新路径（文件现所在），旧路径
		// 单独携带。porcelain v1 无字段分隔符，文件名真含 " -> " 时本格式
		// 有固有歧义，按首个分隔拆分（该场景极罕见，v2 的 TAB 分隔才能根治）
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			if i := strings.Index(f.Path, " -> "); i >= 0 {
				f.OrigPath = f.Path[:i]
				f.Path = f.Path[i+4:]
			}
		}
		switch {
		case f.Untracked:
			st.Untracked = append(st.Untracked, f)
		default:
			if x != ' ' && x != '?' {
				st.Staged = append(st.Staged, f)
			}
			if y != ' ' && y != '?' {
				st.Unstaged = append(st.Unstaged, f)
			}
		}
	}
	return st, nil
}

// CollectChanges 逐仓库读取状态并压平成侧栏改动列表。
// 并发上限 8 个 git 进程；单个仓库失败不影响其它仓库。
// 侧栏分区分组顺序：先 unstaged、再 staged、最后 untracked。
func CollectChanges(repos []Repo) []Change {
	return CollectChangesChecked(repos).Changes
}

// CollectChangesResult 是一次改动采集的结果。Failed 记录读取失败的仓库
// （路径 → 错误）：失败不能当作「没有改动」，否则瞬态失败（rebase 中、
// index 被锁或损坏）会把用户正在看的改动整段抹掉。调用方应沿用上一版
// 模型里失败仓库的条目。
type CollectChangesResult struct {
	Changes []Change
	Failed  map[string]error
}

// CollectChangesChecked 同 CollectChanges，并返回读取失败的仓库。
func CollectChangesChecked(repos []Repo) CollectChangesResult {
	return CollectChangesCheckedContext(context.Background(), repos)
}

// CollectChangesCheckedContext 是 CollectChangesChecked 的可取消版本：ctx 取消
// 后不再启动排队仓库的子进程，返回的 result 只供调用方丢弃（含取消错误项）。
func CollectChangesCheckedContext(ctx context.Context, repos []Repo) CollectChangesResult {
	type entry struct {
		status   *RepoStatus
		unstaged map[string]lineStat
		staged   map[string]lineStat
		err      error
	}
	perRepo := mapLimitContext(ctx, repos, 8, func(repo Repo) entry {
		st, err := ReadStatusContext(ctx, repo.Path)
		if err != nil {
			return entry{err: err}
		}
		e := entry{status: st}
		// 只对真有改动的分区取 numstat：干净仓库不多跑两条 git 进程
		if ctx.Err() != nil {
			return entry{err: ctx.Err()}
		}
		if len(st.Unstaged) > 0 {
			if e.unstaged, err = readNumstatContext(ctx, repo.Path, false); err != nil {
				return entry{err: err}
			}
		}
		if len(st.Staged) > 0 {
			if e.staged, err = readNumstatContext(ctx, repo.Path, true); err != nil {
				return entry{err: err}
			}
		}
		return e
	})

	var result CollectChangesResult
	for i, e := range perRepo {
		repo := repos[i]
		if e.err == nil && e.status == nil {
			// mapLimitContext 因取消未启动该仓库的读取：归入失败项，
			// 保持 status/err 二选一的返回不变量（调用方整包丢弃）。
			if result.Failed == nil {
				result.Failed = map[string]error{}
			}
			result.Failed[repo.Path] = context.Canceled
			continue
		}
		if e.err != nil {
			if result.Failed == nil {
				result.Failed = map[string]error{}
			}
			result.Failed[repo.Path] = e.err
			continue
		}
		for _, f := range e.status.Unstaged {
			stat := e.unstaged[f.Path]
			result.Changes = append(result.Changes, Change{
				RepoPath: repo.Path, RepoRel: repo.Rel, Path: f.Path, OrigPath: f.OrigPath,
				Section: "unstaged", Code: string(f.Y), Added: stat.added, Deleted: stat.deleted,
			})
		}
		for _, f := range e.status.Staged {
			stat := e.staged[f.Path]
			result.Changes = append(result.Changes, Change{
				RepoPath: repo.Path, RepoRel: repo.Rel, Path: f.Path, OrigPath: f.OrigPath,
				Section: "staged", Code: string(f.X), Added: stat.added, Deleted: stat.deleted,
			})
		}
		for _, f := range e.status.Untracked {
			// 未跟踪文件没有 git diff：文本按行数计新增，二进制/目录/读失败 0
			added := 0
			if content, ok, err := ReadWorktreeFileContext(ctx, repo.Path, f.Path); err == nil && ok {
				added = countTextLines(content)
			}
			result.Changes = append(result.Changes, Change{
				RepoPath: repo.Path, RepoRel: repo.Rel, Path: f.Path, OrigPath: f.OrigPath,
				Section: "untracked", Code: "?", Added: added,
			})
		}
	}
	return result
}

// lineStat 是 numstat 的一项行数统计。
type lineStat struct{ added, deleted int }

// readNumstatContext 读一个分区各文件的行数增删；-M 与 porcelain 的改名状态对齐，
// -z 免去路径转义与改名路径歧义。
func readNumstatContext(ctx context.Context, repoPath string, staged bool) (map[string]lineStat, error) {
	args := []string{"diff", "--numstat", "-z", "-M"}
	if staged {
		args = []string{"diff", "--cached", "--numstat", "-z", "-M"}
	}
	out, err := RunContext(ctx, repoPath, append(args, "--")...)
	if err != nil {
		return nil, err
	}
	return parseNumstatZ(out), nil
}

// parseNumstatZ 解析 git diff --numstat -z 输出。普通项是
// "added\tdeleted\tpath\0"；改名项是 "added\tdeleted\t\0old\0new\0"，
// 统计归到新路径（与 Change.Path 口径一致）。二进制项"- -"跳过。
func parseNumstatZ(out string) map[string]lineStat {
	stats := map[string]lineStat{}
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if f == "" {
			continue
		}
		parts := strings.SplitN(f, "\t", 3)
		if len(parts) < 3 {
			continue
		}
		path := parts[2]
		if path == "" {
			if i+2 >= len(fields) {
				break
			}
			path = fields[i+2] // old 在 fields[i+1]
			i += 2
		}
		added, okA := parseNumstatCount(parts[0])
		deleted, okD := parseNumstatCount(parts[1])
		if !okA || !okD {
			continue
		}
		stats[path] = lineStat{added: added, deleted: deleted}
	}
	return stats
}

func parseNumstatCount(s string) (int, bool) {
	if s == "-" {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return n, true
}

// countTextLines 统计未跟踪文本文件行数：末尾无换行算一行，前 8K 含 NUL
// 视为二进制计 0（与 diff 的二进制判定口径一致）。
func countTextLines(content string) int {
	if content == "" {
		return 0
	}
	head := content
	if len(head) > 8192 {
		head = head[:8192]
	}
	if strings.IndexByte(head, 0) >= 0 {
		return 0
	}
	n := strings.Count(content, "\n")
	if content[len(content)-1] != '\n' {
		n++
	}
	return n
}
