package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// configVersion 是 config.json 的结构版本；读取时以当前版本为准，结构
// 变更在这里做迁移。
const configVersion = 1

// Config 是应用级配置（config.json），跨 tab 共享、重启后保留。
type Config struct {
	Version   int          `json:"version"`
	Diff      DiffPrefs    `json:"diff"`
	Logging   LoggingPrefs `json:"logging"`
	TabGroups []TabGroup   `json:"tabGroups,omitempty"`
}

const (
	LogLevelDebug = "debug"
	LogLevelInfo  = "info"
	LogLevelWarn  = "warn"
	LogLevelError = "error"
)

// LoggingPrefs 是日志偏好：默认开启（Enabled 缺省/nil=true）、默认 info。
// 开关/级别显式切换即落盘，运行时同步应用到 applog。
type LoggingPrefs struct {
	Enabled *bool  `json:"enabled,omitempty"`
	Level   string `json:"level,omitempty"`
}

// IsEnabled 报告记录日志是否开启；nil 表示配置缺失/旧版，默认开启。
func (p LoggingPrefs) IsEnabled() bool {
	return p.Enabled == nil || *p.Enabled
}

// SetEnabled 显式写入开关值（false 也需落盘，不能用零值表达缺省开启）。
func (p *LoggingPrefs) SetEnabled(on bool) {
	p.Enabled = &on
}

// NormalizeLogLevel 把级别收敛到 debug/info/warn/error；空/非法回退 info。
func NormalizeLogLevel(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case LogLevelDebug:
		return LogLevelDebug
	case LogLevelWarn:
		return LogLevelWarn
	case LogLevelError:
		return LogLevelError
	default:
		return LogLevelInfo
	}
}

// TabGroup 是一条 tab 自动配色规则：按根路径 glob 命中后套用预设颜色键。
// 规则归 config.json（所有 tab 共享）；tab 上的手动颜色仍归 session.json。
type TabGroup struct {
	Path  string `json:"path"`
	Color string `json:"color"`
}

// DiffPrefs 是 diff 查看的全局偏好（三个开关各只有一个值，不按文件/tab
// 区分）：显式切换即落盘，打开内容只读不写。
type DiffPrefs struct {
	Layout   int  `json:"layout"`   // 0=统一 1=分栏
	Expand   bool `json:"expand"`   // 展开未修改
	ShowDiff bool `json:"showDiff"` // 目录列表「查看 diff」
}

// LoadConfig 读取应用配置；文件缺失或损坏返回默认值（统一布局、折叠
// 未修改、不勾选「查看 diff」）。非法 layout 收敛到统一，避免坏值让
// 官方 diff 视图拿到未知布局。
func LoadConfig(dir string) Config {
	cfg := Config{Version: configVersion, Logging: LoggingPrefs{Level: LogLevelInfo}}
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		return cfg
	}
	var f Config
	if err := json.Unmarshal(data, &f); err != nil {
		return cfg
	}
	f.Version = configVersion
	f.Logging.Level = NormalizeLogLevel(f.Logging.Level)
	if f.Diff.Layout != 1 {
		f.Diff.Layout = 0
	}
	return f
}

// SaveConfig 持久化应用配置。偏好是便利功能：写失败由调用方静默，
// 内存值仍然生效（下次显式操作会重试）。
func SaveConfig(dir string, c Config) error {
	c.Version = configVersion
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "config.json"), data, 0o644)
}
