package store

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
)

func TestRememberRecentTopAndDedupe(t *testing.T) {
	dir := t.TempDir()

	RememberRecent(dir, "D:/a")
	RememberRecent(dir, "D:/b")
	got := RememberRecent(dir, "D:/a")

	if got[0] != "D:/a" {
		t.Errorf("recent = %v, want D:/a first", got)
	}
	if len(got) != 2 {
		t.Errorf("recent = %v, want 2 entries", got)
	}
	if loaded := LoadRecent(dir); len(loaded) != 2 || loaded[0] != "D:/a" {
		t.Errorf("loaded = %v, want D:/a first after reload", loaded)
	}
}

func TestLoadRecentMissingFile(t *testing.T) {
	if got := LoadRecent(t.TempDir()); got != nil {
		t.Errorf("LoadRecent(missing) = %v, want nil", got)
	}
}

func TestLoadRecentCorruptFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "recent.json"), []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := LoadRecent(dir); got != nil {
		t.Errorf("LoadRecent(corrupt) = %v, want nil", got)
	}
}

func TestRememberRecentCapFifty(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 60; i++ {
		RememberRecent(dir, fmt.Sprintf("D:/repos-%02d", i))
	}
	got := LoadRecent(dir)
	if len(got) != 50 {
		t.Errorf("recent = %d entries, want capped at 50", len(got))
	}
	if got[0] != "D:/repos-59" {
		t.Errorf("recent[0] = %q, want latest first", got[0])
	}
}

// 手动移除最近使用项：按路径删一条、保持其余顺序并立即落盘；
// 移除最后一项也写回空列表，重启不会复活。
func TestForgetRecentRemovesAndPersists(t *testing.T) {
	dir := t.TempDir()
	RememberRecent(dir, "D:/a")
	RememberRecent(dir, "D:/b")
	RememberRecent(dir, "D:/c")

	want := []string{"D:/c", "D:/a"}
	if got := ForgetRecent(dir, "D:/b"); !slices.Equal(got, want) {
		t.Errorf("ForgetRecent(b) = %v, want %v", got, want)
	}
	if loaded := LoadRecent(dir); !slices.Equal(loaded, want) {
		t.Errorf("LoadRecent after forget = %v, want %v", loaded, want)
	}
	if got := ForgetRecent(dir, "D:/missing"); !slices.Equal(got, want) {
		t.Errorf("ForgetRecent(missing) = %v, want unchanged %v", got, want)
	}

	// 移除最后一项：文件写回空数组，不能留下旧条目在下次启动复活
	ForgetRecent(dir, "D:/c")
	if got := ForgetRecent(dir, "D:/a"); len(got) != 0 {
		t.Errorf("ForgetRecent(last) = %v, want empty", got)
	}
	if loaded := LoadRecent(dir); len(loaded) != 0 {
		t.Errorf("LoadRecent after removing all = %v, want empty", loaded)
	}
}

// 并发移除连续点击：读-改-写互斥，每个移除都落盘，不因后写覆盖前写而复活。
func TestForgetRecentConcurrentWritesDoNotLoseRemovals(t *testing.T) {
	dir := t.TempDir()
	const n = 20
	for i := 0; i < n; i++ {
		RememberRecent(dir, fmt.Sprintf("D:/repos-%02d", i))
	}
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			ForgetRecent(dir, fmt.Sprintf("D:/repos-%02d", i))
		}()
	}
	wg.Wait()
	if got := LoadRecent(dir); len(got) != 0 {
		t.Errorf("recent after concurrent removals = %v, want empty", got)
	}
}

func TestSessionRoundtrip(t *testing.T) {
	dir := t.TempDir()
	if got := LoadSession(dir); got != nil {
		t.Fatalf("LoadSession(missing) = %v, want nil", got)
	}
	want := Session{Tabs: []Tab{
		{Root: "/a"},
		{Root: "/b", Name: "前端", Color: "red"},
	}, Active: 1}
	if err := SaveSession(dir, want); err != nil {
		t.Fatal(err)
	}
	got := LoadSession(dir)
	if got == nil || len(got.Tabs) != 2 || got.Tabs[1] != want.Tabs[1] || got.Active != 1 {
		t.Fatalf("LoadSession() = %+v, want %+v", got, want)
	}
}

// 旧版 session.json 只有 roots 字符串；读取时转换为带空元数据的 Tab。
func TestLoadSessionLegacyRoots(t *testing.T) {
	dir := t.TempDir()
	data := []byte(`{"roots":["/a","/b"],"active":1}`)
	if err := os.WriteFile(filepath.Join(dir, "session.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	got := LoadSession(dir)
	want := []Tab{{Root: "/a"}, {Root: "/b"}}
	if got == nil || len(got.Tabs) != 2 || got.Tabs[0] != want[0] || got.Tabs[1] != want[1] || got.Active != 1 {
		t.Fatalf("LoadSession(legacy) = %+v, want tabs %+v active 1", got, want)
	}
}

func TestLoadSessionCorruptFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "session.json"), []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := LoadSession(dir); got != nil {
		t.Errorf("LoadSession(corrupt) = %v, want nil", got)
	}
}

func TestSaveSessionEmptyOverwrites(t *testing.T) {
	dir := t.TempDir()
	if err := SaveSession(dir, Session{Tabs: []Tab{{Root: "/a"}}, Active: 0}); err != nil {
		t.Fatal(err)
	}
	// 全 pick 关闭：空会话必须覆盖旧记录，否则旧 tab 在下次启动复活
	if err := SaveSession(dir, Session{Tabs: nil, Active: -1}); err != nil {
		t.Fatal(err)
	}
	got := LoadSession(dir)
	if got == nil || len(got.Tabs) != 0 {
		t.Fatalf("LoadSession() = %+v, want empty tabs", got)
	}
}

func TestLoadSessionFiltersEmptyRoots(t *testing.T) {
	dir := t.TempDir()
	data := []byte(`{"tabs":[{"root":"/a"},{"root":""},{"root":"/b"}],"active":2}`)
	if err := os.WriteFile(filepath.Join(dir, "session.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	got := LoadSession(dir)
	if got == nil || len(got.Tabs) != 2 || got.Active != 2 {
		t.Fatalf("LoadSession() = %+v, want 2 tabs with active 2", got)
	}
}

func TestConfigRoundtrip(t *testing.T) {
	dir := t.TempDir()
	// 缺失文件 → 默认值（统一、折叠、不勾选）
	if got := LoadConfig(dir); got.Diff != (DiffPrefs{}) {
		t.Fatalf("LoadConfig(missing) = %+v, want defaults", got.Diff)
	}
	want := Config{Diff: DiffPrefs{Layout: 1, Expand: true, ShowDiff: true}}
	if err := SaveConfig(dir, want); err != nil {
		t.Fatal(err)
	}
	if got := LoadConfig(dir); got.Diff != want.Diff {
		t.Fatalf("LoadConfig() = %+v, want %+v", got.Diff, want.Diff)
	}
}

// LoggingPrefs：缺失/旧版配置默认开启且 level=info；显式关闭可持久化；
// 非法 level 收敛 info。
func TestLoggingPrefsDefaultsAndRoundtrip(t *testing.T) {
	dir := t.TempDir()
	if got := LoadConfig(dir); !got.Logging.IsEnabled() || got.Logging.Level != LogLevelInfo {
		t.Fatalf("missing config logging = %+v, want enabled info", got.Logging)
	}
	// 旧版仅有 diff 字段：同样默认开启 info
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"version":1,"diff":{"layout":0}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := LoadConfig(dir); !got.Logging.IsEnabled() || got.Logging.Level != LogLevelInfo {
		t.Fatalf("legacy config logging = %+v, want enabled info", got.Logging)
	}
	// 显式关闭 + debug 持久化
	cfg := LoadConfig(dir)
	cfg.Logging.SetEnabled(false)
	cfg.Logging.Level = LogLevelDebug
	if err := SaveConfig(dir, cfg); err != nil {
		t.Fatal(err)
	}
	got := LoadConfig(dir)
	if got.Logging.IsEnabled() || got.Logging.Level != LogLevelDebug {
		t.Fatalf("roundtrip logging = %+v, want disabled debug", got.Logging)
	}
	// 非法 level 收敛 info
	raw := []byte(`{"version":1,"logging":{"enabled":true,"level":"verbose"}}`)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := LoadConfig(dir); got.Logging.Level != LogLevelInfo {
		t.Fatalf("invalid level = %q, want info", got.Logging.Level)
	}
}

func TestConfigTabGroupsRoundtrip(t *testing.T) {
	dir := t.TempDir()
	want := []TabGroup{
		{Path: "/Users/me/work", Color: "blue"},
		{Path: "/Users/me/**/client", Color: "green"},
	}
	if err := SaveConfig(dir, Config{TabGroups: want}); err != nil {
		t.Fatal(err)
	}
	got := LoadConfig(dir).TabGroups
	if len(got) != len(want) {
		t.Fatalf("tab groups = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("tab groups[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// SSH 服务器档案往返：非秘密字段规范化落盘（host 小写、默认端口 22、
// 认证方式收敛），缺失/损坏降级为空，文件 0600。
func TestSSHServerStoreRoundtrip(t *testing.T) {
	dir := t.TempDir()
	if got := LoadSSHServers(dir); got != nil {
		t.Fatalf("LoadSSHServers(missing) = %v, want nil", got)
	}
	want := []SSHServer{
		{User: " Root ", Host: "Example.COM", Port: 0, Auth: ""},
		{User: "u", Host: "h", Port: 2222, Auth: SSHAuthPassword},
	}
	if err := SaveSSHServers(dir, want); err != nil {
		t.Fatal(err)
	}
	got := LoadSSHServers(dir)
	if len(got) != 2 {
		t.Fatalf("LoadSSHServers = %+v, want 2", got)
	}
	if got[0] != (SSHServer{User: "Root", Host: "example.com", Port: 22, Auth: SSHAuthKeys}) {
		t.Errorf("normalized[0] = %+v", got[0])
	}
	if got[1] != (SSHServer{User: "u", Host: "h", Port: 2222, Auth: SSHAuthPassword}) {
		t.Errorf("normalized[1] = %+v", got[1])
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, "ssh_servers.json"))
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("ssh_servers.json mode = %o, want 600", perm)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "ssh_servers.json"), []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LoadSSHServers(dir); got != nil {
		t.Errorf("LoadSSHServers(corrupt) = %v, want nil", got)
	}
}

// 同目标（规范化后相同）更新不重复；移除保持其余顺序；清空后落盘 [] 不复
// 活旧记录。
func TestSSHServerStoreUpsertDedupeNormalizes(t *testing.T) {
	dir := t.TempDir()
	list := UpsertSSHServer(nil, SSHServer{User: "u", Host: "H", Port: 0, Auth: SSHAuthKeys})
	list = UpsertSSHServer(list, SSHServer{User: "u", Host: "h", Port: 22, Auth: SSHAuthPassword})
	if len(list) != 1 || list[0].Auth != SSHAuthPassword || list[0].Key() != "u@h:22" {
		t.Fatalf("upsert dedupe = %+v, want single normalized password entry", list)
	}
	list = UpsertSSHServer(list, SSHServer{User: "u", Host: "other", Port: 2222, Auth: "weird"})
	if len(list) != 2 || list[1].Auth != SSHAuthKeys || list[1].Key() != "u@other:2222" {
		t.Fatalf("upsert second = %+v", list)
	}
	list = UpsertSSHServer(list, SSHServer{User: "", Host: "h"})
	if len(list) != 2 {
		t.Errorf("invalid server should be ignored: %+v", list)
	}
	list = RemoveSSHServer(list, "u@h:22")
	if len(list) != 1 || list[0].Key() != "u@other:2222" {
		t.Fatalf("remove = %+v, want other preserved", list)
	}
	if err := SaveSSHServers(dir, list); err != nil {
		t.Fatal(err)
	}
	if err := SaveSSHServers(dir, nil); err != nil {
		t.Fatal(err)
	}
	if got := LoadSSHServers(dir); len(got) != 0 {
		t.Errorf("empty save reloaded = %+v, want empty", got)
	}
}

func TestLoadConfigCorruptAndInvalid(t *testing.T) {
	dir := t.TempDir()
	// 损坏 → 默认值
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := LoadConfig(dir); got.Diff != (DiffPrefs{}) {
		t.Errorf("LoadConfig(corrupt) = %+v, want defaults", got.Diff)
	}
	// 非法 layout 收敛到统一
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"diff":{"layout":7,"expand":true}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got := LoadConfig(dir)
	if got.Diff.Layout != 0 || !got.Diff.Expand {
		t.Errorf("LoadConfig(invalid layout) = %+v, want layout 0 expand true", got.Diff)
	}
}
